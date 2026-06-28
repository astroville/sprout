# frozen_string_literal: true

require_relative "sprout/version"
require_relative "sprout/errors"
require_relative "sprout/equality"
require_relative "sprout/record_key"
require_relative "sprout/dialect"
require_relative "sprout/loader"
require_relative "sprout/validator"
require_relative "sprout/executor"
require_relative "sprout/engine"
require_relative "sprout/db/adapter"

# Sprout applies declarative YAML seed files to a relational database idempotently,
# with change-tracking, checksum-based file skipping, and dependsOn ordering. It is
# a native Ruby implementation of /spec/format.md, certified against the shared
# /conformance corpus.
#
# The host app owns the DB connection; Sprout borrows it (mirroring Java's
# caller-owns-the-connection contract). The engine runs at app boot:
#
#   require "sprout"
#   db = SQLite3::Database.new("app.db")
#   Sprout.apply(db, base_path: "db/seed/")
module Sprout
  module_function

  # apply discovers, orders, and applies seeds against the host's connection,
  # honoring the §12 checksum skip (unchanged files are skipped entirely). Returns a
  # Result of per-file/per-entry outcomes. The caller owns the connection: Sprout
  # never opens or closes it.
  #
  # Source: pass base_path: to read from a directory (default "db/seed/"), or
  # content: a {filename => bytes} map (the conformance/content-map path).
  #
  # adapter:/dialect: override auto-detection; validate: true opts into JSON-Schema
  # pre-validation; history: false disables sprout_history recording.
  def apply(connection, base_path: "db/seed/", content: nil, adapter: nil,
            dialect: nil, validate: false, history: true)
    run(connection, base_path: base_path, content: content, adapter: adapter,
        dialect: dialect, validate: validate, history: history, force: false)
  end

  # force_apply bypasses the §12 checksum skip and re-runs every file's entries
  # (the conformance "second_apply: entries" path). All other semantics are
  # identical to apply.
  def force_apply(connection, base_path: "db/seed/", content: nil, adapter: nil,
                  dialect: nil, validate: false, history: true)
    run(connection, base_path: base_path, content: content, adapter: adapter,
        dialect: dialect, validate: validate, history: history, force: true)
  end

  # run is the shared core for apply/force_apply.
  def run(connection, base_path:, content:, adapter:, dialect:, validate:, history:, force:)
    db = adapter || build_adapter(connection, dialect)
    files =
      if content
        Loader.load_from_content(content.keys, content, validate: validate)
      else
        Loader.load_from_dir(base_path, validate: validate)
      end
    Engine.new(db, record_history: history, force: force).apply_files(files)
  end

  # build_adapter auto-detects the adapter family from the connection's class and
  # selects the matching dialect, unless an explicit dialect was supplied. Only the
  # raw sqlite3 adapter ships in this delivery; an ActiveRecord adapter is future.
  def build_adapter(connection, dialect)
    case connection.class.name
    when "SQLite3::Database"
      require_relative "sprout/db/sqlite3_adapter"
      DB::SQLite3Adapter.new(connection, dialect: dialect || Dialect::Sqlite.new)
    else
      raise UnsupportedConnectionError,
            "sprout: cannot derive an adapter for #{connection.class} — " \
            "pass an explicit adapter: (e.g. Sprout::DB::SQLite3Adapter.new(conn))"
    end
  end
end
