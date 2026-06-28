# frozen_string_literal: true

require "bigdecimal"

module Conformance
  # CORPUS_DIR is the shared, language-neutral corpus (/conformance). Resolved from
  # this file's own path so the backend schema constants do not depend on the load
  # order of Conformance::CONFORMANCE_DIR (defined in runner.rb, required after this).
  CORPUS_DIR = File.expand_path("../../../conformance", __dir__)
  # A Backend supplies the per-dialect plumbing the (backend-agnostic) Runner needs:
  # a fresh per-case schema, a Sprout adapter under test, raw SELECT/exec for the
  # comparator surfaces, and the dialect's identifier quoting + placeholder rendering.
  #
  # Every backend's raw read (#query_raw) returns Array<Hash{String col => value}>
  # so the shared comparator (assert_value / match_rows) is identical across SQLite,
  # Postgres, and MySQL — the SAME expected.yaml is diffed against every dialect.
  #
  # Three concrete backends:
  #   * SqliteBackend   — in-memory, the existing reference path.
  #   * PostgresBackend  — real local Postgres over the `pg` gem.
  #   * Mysql2Backend    — real local MySQL over the `mysql2` gem.

  # SqliteBackend runs each case in a fresh in-memory SQLite DB (the original
  # reference harness behavior), now expressed through the Backend interface.
  class SqliteBackend
    SCHEMA_SQL = File.join(CORPUS_DIR, "schema.sql")

    def self.available?
      require "sqlite3"
      true
    rescue LoadError
      false
    end

    def name
      "sqlite"
    end

    # reset_schema opens a fresh :memory: DB and loads the SQLite schema. SQLite's
    # :memory: gives a clean slate per case with no DROP dance.
    def reset_schema
      require "sqlite3"
      require "sprout/db/sqlite3_adapter"
      @db = SQLite3::Database.new(":memory:")
      @db.results_as_hash = true
      @db.execute_batch(File.read(SCHEMA_SQL, encoding: "UTF-8"))
      @dialect = Sprout::Dialect::Sqlite.new
      @adapter = Sprout::DB::SQLite3Adapter.new(@db)
    end

    def connection
      @db
    end

    attr_reader :adapter

    def quote(identifier)
      @dialect.quote(identifier)
    end

    def placeholder(index)
      @dialect.placeholder(index)
    end

    def exec_raw(sql, binds = [])
      @db.execute(sql, sqlite_binds(binds))
    end

    # query_raw returns Array<Hash{String col => value}>. results_as_hash yields a
    # hash with both string-name and integer-index keys; keep only the string keys.
    def query_raw(sql)
      @db.execute(sql).map { |row| row.reject { |k, _| k.is_a?(Integer) } }
    end

    def close
      @db&.close
      @db = nil
    end

    private

    def sqlite_binds(binds)
      binds.map do |v|
        case v
        when BigDecimal
          v.frac.zero? ? v.to_i : v.to_s("F")
        else
          v
        end
      end
    end
  end

  # PostgresBackend runs each case against a REAL local Postgres over the `pg` gem.
  # It cannot use SQLite's :memory: trick, so it drops the case + metadata tables and
  # reloads schema.postgres.sql before each case (mirroring go/conformance/postgres_test.go).
  class PostgresBackend
    SCHEMA = File.join(CORPUS_DIR, "schema.postgres.sql")
    DEFAULT_DSN = "postgres://bwheeler@localhost:5432/sprout_conformance_ruby"

    # pgTargetTables: metadata tables (engine-created) first, then user tables in FK
    # order (children before parents) so DROP ... CASCADE leaves a clean slate.
    TARGET_TABLES = [
      "sprout_history", "sprout_checksum",
      %("order"), "membership", "account", "product", "category"
    ].freeze

    # available? probes reachability: the pg gem loads and a connection pings. Returns
    # [false, reason] so the spec can skip cleanly with a clear message.
    def self.available?
      require "pg"
      conn = PG.connect(PostgresBackend.conninfo)
      conn.exec("SELECT 1")
      conn.close
      [true, nil]
    rescue LoadError => e
      [false, "pg gem not installed: #{e.message}"]
    rescue StandardError => e
      [false, "postgres unreachable (#{PostgresBackend.dsn}): #{e.message}"]
    end

    def self.dsn
      ENV["SPROUT_PG_DSN"] || DEFAULT_DSN
    end

    # conninfo builds the pg connect argument. SPROUT_PG_DSN (a libpq URI) wins;
    # otherwise discrete SPROUT_PG_* env vars layer over the trust-auth defaults.
    def self.conninfo
      return ENV["SPROUT_PG_DSN"] if ENV["SPROUT_PG_DSN"]

      {
        host: ENV["SPROUT_PG_HOST"] || "localhost",
        port: (ENV["SPROUT_PG_PORT"] || "5432").to_i,
        user: ENV["SPROUT_PG_USER"] || "bwheeler",
        dbname: ENV["SPROUT_PG_DB"] || "sprout_conformance_ruby"
      }.tap { |h| h[:password] = ENV["SPROUT_PG_PASSWORD"] if ENV["SPROUT_PG_PASSWORD"] }
    end

    def name
      "postgres"
    end

    def reset_schema
      require "pg"
      require "sprout/db/pg_adapter"
      @conn ||= PG.connect(PostgresBackend.conninfo)
      TARGET_TABLES.each do |tbl|
        @conn.exec("DROP TABLE IF EXISTS #{tbl} CASCADE")
      end
      @conn.exec(File.read(SCHEMA, encoding: "UTF-8"))
      @dialect = Sprout::Dialect::Postgres.new
      @adapter = Sprout::DB::PgAdapter.new(@conn)
    end

    def connection
      @conn
    end

    attr_reader :adapter

    def quote(identifier)
      @dialect.quote(identifier)
    end

    def placeholder(index)
      @dialect.placeholder(index)
    end

    # exec_raw runs a preload INSERT with $N binds. BigDecimal binds as a scale-
    # preserving string so Postgres parses the exact NUMERIC (case 13 value-equality).
    def exec_raw(sql, binds = [])
      @conn.exec_params(sql, binds.map { |v| pg_bind(v) }).clear
    end

    # query_raw returns Array<Hash{String col => String|nil}>. With no result type
    # map the pg gem returns every column as text — exactly what the comparator wants
    # for the text surfaces, and a numeric-looking string the §4.2 decimal rule coerces.
    def query_raw(sql)
      res = @conn.exec(sql)
      rows = res.to_a
      res.clear
      rows
    end

    def close
      @conn&.close
      @conn = nil
    end

    private

    def pg_bind(v)
      case v
      when BigDecimal
        v.frac.zero? ? v.to_i.to_s : v.to_s("F")
      when nil
        nil
      else
        v
      end
    end
  end

  # Mysql2Backend runs each case against a REAL local MySQL over the `mysql2` gem. It
  # drops the case + metadata tables (FK checks disabled during the drop) and reloads
  # schema.mysql.sql before each case (mirroring go/conformance/mysql_test.go).
  class Mysql2Backend
    SCHEMA = File.join(CORPUS_DIR, "schema.mysql.sql")

    # mysqlTargetTables: metadata tables first, then user tables in FK order. The
    # reserved-word table is backtick-quoted.
    TARGET_TABLES = [
      "sprout_history", "sprout_checksum",
      "`order`", "membership", "account", "product", "category"
    ].freeze

    def self.available?
      require "mysql2"
      client = Mysql2::Client.new(Mysql2Backend.connect_opts)
      client.query("SELECT 1")
      client.close
      [true, nil]
    rescue LoadError => e
      [false, "mysql2 gem not installed: #{e.message}"]
    rescue StandardError => e
      [false, "mysql unreachable (#{Mysql2Backend.dsn}): #{e.message}"]
    end

    def self.dsn
      ENV["SPROUT_MYSQL_DSN"] || "root@tcp(127.0.0.1:3306)/sprout_conformance_ruby"
    end

    # connect_opts builds the Mysql2::Client option hash. SPROUT_MYSQL_DSN is parsed
    # if present; otherwise discrete SPROUT_MYSQL_* env vars layer over the no-password
    # root defaults. cast_booleans is left default; decimals come back as BigDecimal.
    def self.connect_opts
      opts = {
        host: ENV["SPROUT_MYSQL_HOST"] || "127.0.0.1",
        port: (ENV["SPROUT_MYSQL_PORT"] || "3306").to_i,
        username: ENV["SPROUT_MYSQL_USER"] || "root",
        database: ENV["SPROUT_MYSQL_DB"] || "sprout_conformance_ruby"
      }
      pw = ENV["SPROUT_MYSQL_PASSWORD"]
      opts[:password] = pw if pw && !pw.empty?
      apply_dsn(opts, ENV["SPROUT_MYSQL_DSN"]) if ENV["SPROUT_MYSQL_DSN"]
      opts
    end

    # apply_dsn parses the Go-style DSN "user[:pass]@tcp(host:port)/db" into the opts
    # hash, so SPROUT_MYSQL_DSN written in the cross-engine form still works here.
    def self.apply_dsn(opts, dsn)
      if (m = dsn.match(%r{\A(?<user>[^:@]+)(?::(?<pass>[^@]*))?@tcp\((?<host>[^:)]+):(?<port>\d+)\)/(?<db>\S+)\z}))
        opts[:username] = m[:user]
        opts[:password] = m[:pass] if m[:pass] && !m[:pass].empty?
        opts[:host] = m[:host]
        opts[:port] = m[:port].to_i
        opts[:database] = m[:db]
      end
    end

    def name
      "mysql"
    end

    def reset_schema
      require "mysql2"
      require "sprout/db/mysql2_adapter"
      @client ||= Mysql2::Client.new(Mysql2Backend.connect_opts)
      @client.query("SET FOREIGN_KEY_CHECKS=0")
      TARGET_TABLES.each { |tbl| @client.query("DROP TABLE IF EXISTS #{tbl}") }
      @client.query("SET FOREIGN_KEY_CHECKS=1")
      load_schema
      @dialect = Sprout::Dialect::MySQL.new
      @adapter = Sprout::DB::Mysql2Adapter.new(@client)
    end

    def connection
      @client
    end

    attr_reader :adapter

    def quote(identifier)
      @dialect.quote(identifier)
    end

    def placeholder(index)
      @dialect.placeholder(index)
    end

    # exec_raw runs a preload INSERT through a prepared statement (? binds). BigDecimal
    # binds as a scale-preserving string so MySQL parses the exact DECIMAL.
    def exec_raw(sql, binds = [])
      stmt = @client.prepare(sql)
      stmt.execute(*binds.map { |v| mysql_bind(v) })
      stmt.close
    end

    # query_raw returns Array<Hash{String col => value}>. cast: true types DECIMAL as
    # BigDecimal and BIGINT as Integer; the comparator's §4.2 decimal rule and the
    # text .to_s path both accept those, and BigDecimal stringifies to a numeric form.
    def query_raw(sql)
      result = @client.query(sql, as: :hash, cast: true)
      result.nil? ? [] : result.to_a
    end

    def close
      @client&.close
      @client = nil
    end

    private

    # load_schema executes schema.mysql.sql statement-by-statement (split on ";") so
    # the mysql2 client does not need multi-statement mode.
    def load_schema
      sql = File.read(SCHEMA, encoding: "UTF-8")
      sql.split(/;\s*$/m).map(&:strip).reject(&:empty?).each do |stmt|
        # Skip pure-comment fragments produced by the split.
        next if stmt.lines.all? { |l| l.strip.empty? || l.strip.start_with?("--") }

        @client.query(stmt)
      end
    end

    def mysql_bind(v)
      case v
      when BigDecimal
        v.frac.zero? ? v.to_i : v.to_s("F")
      else
        v
      end
    end
  end
end
