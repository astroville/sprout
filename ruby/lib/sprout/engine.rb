# frozen_string_literal: true

require_relative "executor"
require_relative "loader"

module Sprout
  # Engine orchestrates the per-file transaction model (format.md §10) over a
  # DB::Adapter. It is the core both Sprout.apply and Sprout.force_apply call.
  class Engine
    def initialize(adapter, record_history: true, force: false)
      @adapter = adapter
      @executor = Executor.new(adapter, record_history: record_history)
      @force = force
    end

    # apply_files runs each topo-ordered file in its own transaction and returns a
    # Result. Metadata tables are created once up-front, OUTSIDE any per-file
    # transaction, so a file that rolls back (§10) does not drop the metadata DDL
    # (format.md §11: created before any checksum/history access).
    def apply_files(files)
      @executor.ensure_metadata
      result = Result.new
      files.each { |sf| result.files << apply_file(sf) }
      result
    end

    private

    # apply_file runs one file as a single transaction (format.md §10): begin,
    # process entries in document order, roll back on the first FAILED entry (no
    # checksum written), otherwise write the checksum inside the txn and commit.
    def apply_file(seed_file)
      # Checksum skip (§12), bypassed under force. Read outside the file txn.
      unless @force
        stored = @executor.stored_checksum(seed_file.name)
        if stored && stored == seed_file.checksum
          return FileResult.new(name: seed_file.name, success: true, skipped: true, entries: [])
        end
      end

      @adapter.begin!
      committed = false
      begin
        entries, success = @executor.execute_entries(seed_file)
        unless success
          # First FAILED entry: roll back the whole file, do not write checksum.
          @adapter.rollback!
          committed = true # rolled back; skip the ensure-rollback
          return FileResult.new(name: seed_file.name, success: false, skipped: false, entries: entries)
        end

        @executor.upsert_checksum(seed_file.name, seed_file.checksum)
        @adapter.commit!
        committed = true
        FileResult.new(name: seed_file.name, success: true, skipped: false, entries: entries)
      ensure
        @adapter.rollback! unless committed
      end
    end
  end
end
