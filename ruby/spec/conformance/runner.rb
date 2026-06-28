# frozen_string_literal: true

require "set"
require "yaml"
require "bigdecimal"

require "sprout"

require_relative "backends"

module Conformance
  # CONFORMANCE_DIR is the shared, language-neutral corpus (/conformance) consumed
  # by this Ruby harness. The harness lives in the gem's test suite, not the corpus.
  CONFORMANCE_DIR = File.expand_path("../../../conformance", __dir__)
  CASES_DIR = File.join(CONFORMANCE_DIR, "cases")
  SCHEMA_SQL = File.join(CONFORMANCE_DIR, "schema.sql")

  module_function

  # case_dirs returns the sorted absolute paths of every case directory.
  def case_dirs
    Dir.children(CASES_DIR).sort.map { |c| File.join(CASES_DIR, c) }.select { |p| File.directory?(p) }
  end

  # Runner drives one case directory end-to-end per RUNNER.md and raises a
  # descriptive error (naming the diverged surface) on any mismatch.
  #
  # It is backend-agnostic: a Backend (SQLite / Postgres / MySQL) supplies a fresh
  # per-case schema, a Sprout adapter, raw SELECT/exec for the comparator, and the
  # dialect's identifier quoting. The four-surface diff and idempotency logic below
  # are identical across backends — the §6 value comparator is shared verbatim, which
  # is the whole point of running the SAME expected.yaml against every dialect.
  class Runner
    def initialize(case_dir, backend)
      @case_dir = case_dir
      @backend = backend
      @name = File.basename(case_dir)
      @expected = YAML.safe_load_file(File.join(case_dir, "expected.yaml"), permitted_classes: [])
    end

    attr_reader :name

    # run executes the full per-case procedure: fresh schema, preload, first apply +
    # four-surface diff, second apply (idempotency). Raises on any failure.
    def run
      @backend.reset_schema

      preload

      first = apply(force: false)
      assert_outcomes(first, @expected["outcomes"])
      assert_tables(@expected["tables"])
      assert_checksum(@expected["checksum"])
      assert_history(@expected["history"])

      snapshot = capture_state
      second_apply(first)
      assert_state_unchanged(snapshot)
    ensure
      @backend.close
    end

    private

    # second_apply runs the idempotency check per RUNNER.md §3.5. Default
    # (checksum) mode asserts every SUCCESSFULLY-applied file is checksum-skipped;
    # `entries` mode force-applies and asserts every entry is SKIPPED.
    #
    # A file whose first apply FAILED (FK rollback, case 08) wrote no checksum, so it
    # legitimately re-runs on the second apply and fails again. The binding
    # invariant for such a file is "no net state change" (assert_state_unchanged),
    # not checksum-skip — so we only require skip for files that first succeeded.
    def second_apply(first)
      mode = @expected["second_apply"] || "checksum"
      if mode == "entries"
        result = apply(force: true)
        result.files.each do |fr|
          fr.entries.each do |e|
            unless e.outcome == Sprout::Outcome::SKIPPED
              raise "[#{@name}] second_apply(entries): expected every entry SKIPPED, " \
                    "got #{Sprout::Outcome.upper(e.outcome)} for #{e.table} #{e.key.inspect}"
            end
          end
        end
      else
        succeeded = first.files.select(&:success).map(&:name).to_set
        result = apply(force: false)
        result.files.each do |fr|
          next unless succeeded.include?(fr.name)
          unless fr.skipped
            raise "[#{@name}] second_apply(checksum): expected file #{fr.name} checksum-skipped, " \
                  "but it ran #{fr.entries.size} entries"
          end
        end
      end
    end

    def apply(force:)
      content = read_seed_content
      conn = @backend.connection
      adapter = @backend.adapter
      if force
        Sprout.force_apply(conn, content: content, adapter: adapter)
      else
        Sprout.apply(conn, content: content, adapter: adapter)
      end
    end

    # read_seed_content reads the manifest and every named seed file as RAW bytes
    # (File.binread) so checksums are byte-faithful, returning a {filename => bytes}
    # map for the content-map apply path.
    def read_seed_content
      manifest = File.binread(File.join(@case_dir, "seeds.list"))
      names = Sprout::Loader.read_manifest(manifest)
      names.each_with_object({}) do |fn, acc|
        acc[fn] = File.binread(File.join(@case_dir, fn))
      end
    end

    # preload INSERTs the expected.yaml `preload:` rows directly, bypassing the
    # engine (RUNNER.md §3.2). A DECIMAL preload value written as a scale-preserving
    # string is inserted as a numeric literal so case 13 is not decided by storage
    # accident; the backend's bind handling keeps it exact on each dialect.
    def preload
      preload = @expected["preload"]
      return unless preload

      preload.each do |table, rows|
        rows.each do |row|
          cols = row.keys
          quoted = cols.map { |c| @backend.quote(c.downcase) }.join(", ")
          placeholders = cols.each_index.map { |i| @backend.placeholder(i + 1) }.join(", ")
          binds = cols.map { |c| preload_bind(row[c]) }
          @backend.exec_raw(
            "INSERT INTO #{@backend.quote(table.downcase)} (#{quoted}) VALUES (#{placeholders})",
            binds
          )
        end
      end
    end

    # preload_bind coerces a manifest preload value into the SQL bind. A
    # scale-preserving decimal string ("1300.00") is bound as a BigDecimal so each
    # backend's bind path stores it as an exact numeric, not text.
    def preload_bind(value)
      if value.is_a?(String) && numeric_string?(value)
        BigDecimal(value)
      else
        value
      end
    end

    # --- surface assertions ---

    def assert_outcomes(result, expected)
      actual = []
      result.files.each do |fr|
        fr.entries.each { |e| actual << { "outcome" => Sprout::Outcome.upper(e.outcome), "entry" => e } }
      end
      expected ||= []
      if actual.size != expected.size
        raise "[#{@name}] outcomes: expected #{expected.size} outcomes, got #{actual.size} " \
              "(#{actual.map { |a| a["outcome"] }.inspect})"
      end
      expected.each_with_index do |exp, i|
        got = actual[i]["outcome"]
        want = exp["outcome"]
        next if got == want

        raise "[#{@name}] outcomes[#{i}]: expected #{want} for #{exp["table"]} #{exp["key"].inspect}, got #{got}"
      end
    end

    def assert_tables(expected)
      (expected || {}).each do |table, exp_rows|
        db_rows = @backend.query_raw("SELECT * FROM #{@backend.quote(table.downcase)}")
        match_rows(table, "tables", exp_rows, db_rows)
      end
    end

    def assert_checksum(expected)
      rows = @backend.query_raw("SELECT file_name, checksum FROM sprout_checksum")
      by_name = rows.each_with_object({}) { |r, acc| acc[r["file_name"]] = r["checksum"] }
      (expected || []).each do |exp|
        fn = exp["file_name"]
        want = exp["checksum"]
        case want
        when "$present"
          sum = by_name[fn]
          unless sum && sum.match?(/\A[0-9a-f]{32}\z/)
            raise "[#{@name}] checksum: file #{fn} expected $present (32-hex), got #{sum.inspect}"
          end
        when "$absent"
          if by_name.key?(fn)
            raise "[#{@name}] checksum: file #{fn} expected $absent, but a row exists (#{by_name[fn].inspect})"
          end
        else
          unless by_name[fn] == want
            raise "[#{@name}] checksum: file #{fn} expected #{want.inspect}, got #{by_name[fn].inspect}"
          end
        end
      end
    end

    def assert_history(expected)
      db_rows = @backend.query_raw("SELECT file_name, table_name, record_key, action FROM sprout_history")
      exp_rows = expected || []
      if db_rows.size != exp_rows.size
        raise "[#{@name}] history: expected #{exp_rows.size} rows, got #{db_rows.size} " \
              "(#{db_rows.map { |r| r.slice("file_name", "table_name", "record_key", "action") }.inspect})"
      end
      sort_key = ->(r) { [r["file_name"], r["table_name"], r["record_key"], r["action"]].map(&:to_s) }
      exp_sorted = exp_rows.sort_by(&sort_key)
      db_sorted = db_rows.sort_by(&sort_key)
      exp_sorted.each_with_index do |exp, i|
        got = db_sorted[i]
        exp.each do |col, want|
          unless got[col].to_s == want.to_s
            raise "[#{@name}] history[#{i}].#{col}: expected #{want.inspect}, got #{got[col].inspect}"
          end
        end
      end
    end

    # match_rows realizes RUNNER.md §4.1 order-independent row matching: omitted
    # columns are not asserted; rows are sorted into a stable canonical order; each
    # asserted column is compared under §4.2 value rules ($auto / null / decimal).
    def match_rows(table, surface, exp_rows, db_rows)
      exp_rows ||= []
      if db_rows.size != exp_rows.size
        raise "[#{@name}] #{surface}.#{table}: expected #{exp_rows.size} rows, got #{db_rows.size}"
      end

      asserted_cols = exp_rows.flat_map(&:keys).uniq
      # DB rows are looked up by the manifest's column name case-INSENSITIVELY: the
      # frozen corpus asserts `userName`, but the Postgres/MySQL schema variants
      # declare that column lowercase `username` (the §7 fold-to-lowercase intent),
      # so the driver returns the key as `username`. Folding both to lowercase lets
      # the SAME expected.yaml diff against every dialect.
      db_rows = db_rows.map { |r| downcase_row_keys(r) }
      # Only columns the manifest pins to a concrete value (never "$auto") can drive
      # a stable cross-side sort: "$auto" is a constant on the manifest side but a
      # distinct rowid on the DB side, so including it would misalign the two sorts.
      sort_cols = asserted_cols.reject do |c|
        exp_rows.any? { |r| r[c] == "$auto" }
      end
      exp_canon = lambda do |row|
        sort_cols.map { |c| canonical_sort_value(row[c]) }
      end
      db_canon = lambda do |row|
        sort_cols.map { |c| canonical_sort_value(row[c.downcase]) }
      end
      exp_sorted = exp_rows.sort_by { |r| exp_canon.call(r) }
      db_sorted = db_rows.sort_by { |r| db_canon.call(r) }

      auto_seen = Hash.new { |h, k| h[k] = [] }
      exp_sorted.each_with_index do |exp, i|
        got = db_sorted[i]
        exp.each do |col, want|
          assert_value(table, surface, col, want, got[col.downcase], auto_seen)
        end
      end
    end

    # downcase_row_keys folds a DB row hash's string keys to lowercase so the
    # comparator can look columns up by the manifest's (possibly mixed-case) name.
    def downcase_row_keys(row)
      row.each_with_object({}) { |(k, v), acc| acc[k.is_a?(String) ? k.downcase : k] = v }
    end

    def assert_value(table, surface, col, want, got, auto_seen)
      if want == "$auto"
        if got.nil?
          raise "[#{@name}] #{surface}.#{table}.#{col}: $auto expected present+non-null, got NULL"
        end
        if auto_seen[col].include?(got)
          raise "[#{@name}] #{surface}.#{table}.#{col}: $auto values must be distinct, repeated #{got.inspect}"
        end
        auto_seen[col] << got
        return
      end

      if want.nil?
        raise "[#{@name}] #{surface}.#{table}.#{col}: expected null, got #{got.inspect}" unless got.nil?
        return
      end

      raise "[#{@name}] #{surface}.#{table}.#{col}: expected #{want.inspect}, got NULL" if got.nil?

      if numeric_assertion?(want) && numeric_value?(got)
        unless to_decimal(want) == to_decimal(got)
          raise "[#{@name}] #{surface}.#{table}.#{col}: expected numeric #{want.inspect}, got #{got.inspect}"
        end
        return
      end

      unless got.to_s == want.to_s
        raise "[#{@name}] #{surface}.#{table}.#{col}: expected #{want.inspect}, got #{got.inspect}"
      end
    end

    # --- idempotency state snapshot ---

    def capture_state
      {
        tables: target_tables.each_with_object({}) { |t, acc| acc[t] = @backend.query_raw("SELECT * FROM #{@backend.quote(t.downcase)}") },
        checksum: @backend.query_raw("SELECT file_name, checksum FROM sprout_checksum ORDER BY file_name"),
        history: @backend.query_raw("SELECT file_name, table_name, record_key, action FROM sprout_history ORDER BY id")
      }
    end

    def assert_state_unchanged(snapshot)
      after = capture_state
      if after[:history].size != snapshot[:history].size
        raise "[#{@name}] idempotency: sprout_history grew from #{snapshot[:history].size} to #{after[:history].size}"
      end
      snapshot[:tables].each do |t, rows|
        if after[:tables][t].size != rows.size
          raise "[#{@name}] idempotency: table #{t} row count changed (#{rows.size} -> #{after[:tables][t].size})"
        end
      end
      unless after[:checksum] == snapshot[:checksum]
        raise "[#{@name}] idempotency: sprout_checksum changed"
      end
    end

    def target_tables
      (@expected["tables"] || {}).keys
    end

    # --- value helpers (RUNNER.md §4.2) ---

    def numeric_assertion?(value)
      (value.is_a?(String) && numeric_string?(value)) || value.is_a?(Numeric)
    end

    def numeric_value?(value)
      case value
      when Numeric then true
      when String then numeric_string?(value)
      else false
      end
    end

    def numeric_string?(str)
      Float(str)
      true
    rescue ArgumentError, TypeError
      false
    end

    def to_decimal(value)
      case value
      when BigDecimal then value
      when Integer then BigDecimal(value.to_s)
      when Float then BigDecimal(value.to_s)
      when String then BigDecimal(value)
      else BigDecimal(value.to_s)
      end
    end

    # canonical_sort_value yields a comparable key for stable row sorting that does
    # not blow up on mixed nil/number/string columns.
    def canonical_sort_value(value)
      return [0, ""] if value.nil?
      return [1, value.to_s] if value.is_a?(String) && !numeric_string?(value)
      return [2, to_decimal(value)] if numeric_value?(value)

      [3, value.to_s]
    end
  end
end
