# frozen_string_literal: true

require_relative "equality"
require_relative "record_key"
require_relative "errors"

module Sprout
  # Outcome is the result of executing one entry (format.md §5.1). The uppercase
  # name is the conformance surface; the lowercase name is the sprout_history
  # `action` value.
  module Outcome
    INSERTED = :inserted
    UPDATED  = :updated
    DELETED  = :deleted
    SKIPPED  = :skipped
    FAILED   = :failed

    UPPER = {
      INSERTED => "INSERTED", UPDATED => "UPDATED", DELETED => "DELETED",
      SKIPPED => "SKIPPED", FAILED => "FAILED"
    }.freeze

    def self.upper(outcome)
      UPPER.fetch(outcome)
    end
  end

  # EntryResult reports one entry's outcome. `key` is the case-folded identity Hash
  # in declaration order (Ruby preserves insertion order), so it doubles as the
  # record_key source and the conformance-harness identity.
  EntryResult = Struct.new(:table, :key, :outcome, :error, keyword_init: true)

  # FileResult reports one seed file's apply. `entries` is empty when `skipped`.
  FileResult = Struct.new(:name, :success, :skipped, :entries, keyword_init: true)

  # Result is the per-file apply report, in apply order.
  Result = Struct.new(:files, keyword_init: true) do
    def initialize(files: [])
      super
    end
  end

  # Executor runs a file's entries against a DB::Adapter. It does NOT manage the
  # transaction boundary — the Engine commits/rolls back around it. The adapter's
  # dialect supplies every identifier quote and bind placeholder.
  class Executor
    def initialize(adapter, record_history: true)
      @adapter = adapter
      @dialect = adapter.dialect
      @record_history = record_history
    end

    # ensure_metadata runs the dialect's idempotent metadata DDL (format.md §11).
    def ensure_metadata
      @dialect.metadata_ddl.each { |ddl| @adapter.exec_update(ddl) }
    end

    # execute_entries runs a file's entries in document order, writing history rows
    # for non-SKIPPED outcomes when enabled. Returns [entries, success]; success is
    # false on the first FAILED entry, at which point processing stops (§10).
    def execute_entries(seed_file)
      results = []
      seed_file.entries.each do |entry|
        res = execute_entry(entry)
        results << res
        return [results, false] if res.outcome == Outcome::FAILED

        if @record_history && res.outcome != Outcome::SKIPPED
          write_history(seed_file.name, entry, res)
        end
      end
      [results, true]
    end

    # --- metadata helpers used by the Engine around the transaction ---

    def stored_checksum(file_name)
      rows = @adapter.exec_query(
        "SELECT checksum FROM sprout_checksum WHERE file_name = #{@dialect.placeholder(1)}",
        [file_name]
      )
      return nil if rows.empty?

      rows.first["checksum"]
    end

    def upsert_checksum(file_name, sum)
      existing = @adapter.exec_query(
        "SELECT 1 FROM sprout_checksum WHERE file_name = #{@dialect.placeholder(1)}",
        [file_name]
      )
      if existing.empty?
        @adapter.exec_update(
          "INSERT INTO sprout_checksum (file_name, checksum) VALUES (#{@dialect.placeholder(1)}, #{@dialect.placeholder(2)})",
          [file_name, sum]
        )
      else
        @adapter.exec_update(
          "UPDATE sprout_checksum SET checksum = #{@dialect.placeholder(1)}, applied_at = CURRENT_TIMESTAMP " \
          "WHERE file_name = #{@dialect.placeholder(2)}",
          [sum, file_name]
        )
      end
    end

    private

    # execute_entry runs one entry's state machine. Any error thrown inside a branch
    # — a Sprout entry-level hard failure (MissingKeyField/FKNotFound/NonScalar) OR
    # a driver error (e.g. a constraint violation) — yields Outcome FAILED with the
    # error attached (format.md §5.2), triggering the file rollback (§10). Load-time
    # errors are raised during parse, before any entry executes, so they are not
    # caught here.
    def execute_entry(entry)
      case entry.action
      when :upsert then execute_upsert(entry)
      when :create then execute_create(entry)
      when :delete then execute_delete(entry)
      else
        failed(entry, Error.new("sprout: unhandled action"))
      end
    rescue StandardError => e
      failed(entry, e)
    end

    def execute_upsert(entry)
      identity = lookup_values(entry)
      resolved = resolve_references(entry.data)
      existing = find_record(entry.table, identity)
      if existing
        changes = detect_changes(existing, resolved)
        return result(entry, identity, Outcome::SKIPPED) if changes.empty?

        update_record(entry.table, identity, changes)
        return result(entry, identity, Outcome::UPDATED)
      end
      insert_record(entry.table, resolved)
      result(entry, identity, Outcome::INSERTED)
    end

    def execute_create(entry)
      identity = lookup_values(entry)
      # CREATE checks existence BEFORE resolving FK directives (format.md §5.2).
      existing = find_record(entry.table, identity)
      return result(entry, identity, Outcome::SKIPPED) if existing

      resolved = resolve_references(entry.data)
      insert_record(entry.table, resolved)
      result(entry, identity, Outcome::INSERTED)
    end

    def execute_delete(entry)
      # DELETE identity is the match map; key is ignored (format.md §5.2).
      identity = lowercase_keys(entry.match)
      # Empty/absent match -> SKIPPED; never delete all rows (format.md §5.2).
      return result(entry, identity, Outcome::SKIPPED) if identity.empty?

      existing = find_record(entry.table, identity)
      return result(entry, identity, Outcome::SKIPPED) if existing.nil?

      delete_record(entry.table, identity)
      result(entry, identity, Outcome::DELETED)
    end

    # lookup_values builds the identity (key->value) Hash for an upsert/create
    # entry, reading key fields from data with names lowercased (format.md §7). A
    # missing key field is an entry-level hard failure (§4.1.2).
    def lookup_values(entry)
      identity = {}
      entry.key_fields.each do |k|
        raise MissingKeyFieldError.new(entry.table, k) unless entry.data.key?(k)

        identity[k.downcase] = entry.data[k]
      end
      identity
    end

    # resolve_references applies FK resolution (format.md §8) and lowercases every
    # key (§7). A field whose value is a Hash is an FK directive resolved to
    # <field>_id; otherwise the scalar passes through.
    def resolve_references(data)
      resolved = {}
      data.each do |field, value|
        if value.is_a?(Hash)
          resolved["#{field.downcase}_id"] = resolve_fk(field, value)
        else
          resolved[field.downcase] = value
        end
      end
      resolved
    end

    # resolve_fk issues SELECT id FROM <field> WHERE <criteria AND-ed> and returns
    # the referenced id. Criteria values MUST be scalar; a non-scalar criterion or a
    # missing row is an entry-level hard failure (format.md §8).
    def resolve_fk(field, criteria)
      crit = {}
      criteria.each do |k, v|
        raise NonScalarCriterionError.new(field, k) if v.is_a?(Hash) || v.is_a?(Array)

        crit[k.downcase] = v
      end
      row = find_column(field, crit, "id")
      raise FKNotFoundError.new(field, criteria) if row.nil?

      row
    end

    # find_record SELECTs * from table matching the identity WHERE clause, returning
    # the row with lowercased column names, or nil if absent.
    def find_record(table, where)
      sql, binds = select_sql(table, "*", where)
      rows = @adapter.exec_query(sql, binds)
      return nil if rows.empty?

      rows.first.each_with_object({}) { |(col, val), acc| acc[col.downcase] = val }
    end

    # find_column SELECTs a single column from table matching where, returning the
    # first row's value, or nil if absent.
    def find_column(table, where, column)
      sql, binds = select_sql(table, @dialect.quote(column.downcase), where)
      rows = @adapter.exec_query(sql, binds)
      return nil if rows.empty?

      rows.first[column.downcase] || rows.first.values.first
    end

    # select_sql builds "SELECT <cols> FROM <table> [WHERE c1 = ? AND ...]" with the
    # table and identity columns always-quoted (§14) and lowercased.
    def select_sql(table, cols, where)
      sql = +"SELECT #{cols} FROM #{@dialect.quote(table.downcase)}"
      binds = []
      unless where.empty?
        clauses = where.keys.each_with_index.map do |col, i|
          binds << where[col]
          "#{@dialect.quote(col)} = #{@dialect.placeholder(i + 1)}"
        end
        sql << " WHERE " << clauses.join(" AND ")
      end
      [sql, binds]
    end

    # insert_record emits INSERT INTO <table> (cols...) VALUES (?...) in declaration
    # order (format.md §9). Table and columns are always-quoted.
    def insert_record(table, data)
      cols = data.keys
      quoted_cols = cols.map { |c| @dialect.quote(c) }.join(", ")
      placeholders = cols.each_index.map { |i| @dialect.placeholder(i + 1) }.join(", ")
      sql = "INSERT INTO #{@dialect.quote(table.downcase)} (#{quoted_cols}) VALUES (#{placeholders})"
      @adapter.exec_update(sql, cols.map { |c| data[c] })
    end

    # update_record emits UPDATE <table> SET <changed cols> WHERE <identity> in
    # declaration order (format.md §9). Only changed fields appear in SET.
    def update_record(table, where, changes)
      binds = []
      idx = 0
      set_clause = changes.keys.map do |col|
        idx += 1
        binds << changes[col]
        "#{@dialect.quote(col)} = #{@dialect.placeholder(idx)}"
      end.join(", ")
      where_clause = where.keys.map do |col|
        idx += 1
        binds << where[col]
        "#{@dialect.quote(col)} = #{@dialect.placeholder(idx)}"
      end.join(" AND ")
      sql = "UPDATE #{@dialect.quote(table.downcase)} SET #{set_clause} WHERE #{where_clause}"
      @adapter.exec_update(sql, binds)
    end

    # delete_record emits DELETE FROM <table> WHERE <identity>.
    def delete_record(table, where)
      binds = []
      where_clause = where.keys.each_with_index.map do |col, i|
        binds << where[col]
        "#{@dialect.quote(col)} = #{@dialect.placeholder(i + 1)}"
      end.join(" AND ")
      sql = "DELETE FROM #{@dialect.quote(table.downcase)} WHERE #{where_clause}"
      @adapter.exec_update(sql, binds)
    end

    # detect_changes returns the resolved fields whose value differs from the
    # existing row, by the §6 value comparator, in declaration order.
    def detect_changes(existing, resolved)
      changes = {}
      resolved.each do |field, new_val|
        old_val = existing[field]
        changes[field] = new_val unless Equality.value_equal?(old_val, new_val)
      end
      changes
    end

    # lowercase_keys returns a copy of the Hash with all keys lowercased (§7),
    # preserving order.
    def lowercase_keys(hash)
      hash.each_with_object({}) { |(k, v), acc| acc[k.downcase] = v }
    end

    # write_history inserts one sprout_history row for a non-SKIPPED entry, with the
    # record_key as canonical JSON in identity declaration order (format.md §11).
    def write_history(file_name, entry, res)
      record_key = RecordKey.serialize(res.key)
      sql = "INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (" \
            "#{@dialect.placeholder(1)}, #{@dialect.placeholder(2)}, #{@dialect.placeholder(3)}, #{@dialect.placeholder(4)})"
      @adapter.exec_update(sql, [file_name, entry.table, record_key, Outcome::upper(res.outcome).downcase])
    end

    def result(entry, identity, outcome)
      EntryResult.new(table: entry.table, key: identity, outcome: outcome, error: nil)
    end

    def failed(entry, error)
      failed_with_key(entry, safe_identity(entry), error)
    end

    def failed_with_key(entry, identity, error)
      EntryResult.new(table: entry.table, key: identity, outcome: Outcome::FAILED, error: error)
    end

    # safe_identity best-effort builds the identity for a FAILED entry's reporting,
    # tolerating a missing key field (used only for the result key, never SQL).
    def safe_identity(entry)
      return lowercase_keys(entry.match) if entry.action == :delete

      identity = {}
      entry.key_fields.each { |k| identity[k.downcase] = entry.data[k] }
      identity
    end
  end
end
