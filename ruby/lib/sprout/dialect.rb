# frozen_string_literal: true

module Sprout
  module Dialect
    # ParamStyle is the declarative descriptor of a dialect's bind-token form
    # (dialect-seam §5). It describes; it never renders. Rendering is placeholder's
    # job.
    module ParamStyle
      POSITIONAL_ANONYMOUS = :positional_anonymous # ?  ?  ?
      POSITIONAL_NUMBERED  = :positional_numbered  # $1 $2 $3
      NAMED                = :named                # @p1 / :p1
    end

    # Base is the Ruby realization of the format.md dialect seam
    # (spec/dialect-seam.md): the small interface through which database-specific
    # SQL behavior is supplied. The engine routes every identifier through #quote
    # and every bind token through #placeholder, and creates metadata tables via
    # #metadata_ddl — it never spells dialect-specific SQL itself.
    class Base
      # The ordered, idempotent CREATE TABLE IF NOT EXISTS statements for
      # sprout_checksum THEN sprout_history (format.md §11). Subclasses override.
      def metadata_ddl
        raise NotImplementedError
      end

      # Always-quote one identifier (already case-folded to lowercase per
      # format.md §7) with the dialect quote char, doubling an embedded quote
      # (format.md §14). No reserved-word list.
      def quote(_identifier)
        raise NotImplementedError
      end

      # Render the bind token for the 1-based index-th parameter, in this
      # dialect's paramstyle. The single SQL-render point for binds (§4.3).
      def placeholder(_index)
        raise NotImplementedError
      end

      # The declarative ParamStyle descriptor (never renders).
      def param_style
        raise NotImplementedError
      end

      # A stable, lowercase dialect identifier (e.g. "sqlite").
      def name
        raise NotImplementedError
      end
    end

    # Sqlite is the conformance-target reference dialect. It emits SQL exactly per
    # the SQLite reference in spec/dialect-seam.md §6.
    class Sqlite < Base
      def name
        "sqlite"
      end

      # ANSI double-quote with an embedded `"` doubled.
      def quote(identifier)
        %("#{identifier.gsub('"', '""')}")
      end

      # SQLite uses positional-anonymous `?`; the index is ignored.
      def placeholder(_index)
        "?"
      end

      def param_style
        ParamStyle::POSITIONAL_ANONYMOUS
      end

      # The exact SQLite DDL from dialect-seam §6.4. sprout_history.id MUST be
      # INTEGER (not BIGINT) for AUTOINCREMENT to attach.
      def metadata_ddl
        [
          <<~SQL.strip,
            CREATE TABLE IF NOT EXISTS sprout_checksum (
                file_name TEXT PRIMARY KEY,
                checksum TEXT NOT NULL,
                applied_at TEXT DEFAULT CURRENT_TIMESTAMP
            )
          SQL
          <<~SQL.strip
            CREATE TABLE IF NOT EXISTS sprout_history (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                file_name TEXT NOT NULL,
                table_name TEXT NOT NULL,
                record_key TEXT NOT NULL,
                action TEXT NOT NULL,
                applied_at TEXT DEFAULT CURRENT_TIMESTAMP
            )
          SQL
        ]
      end
    end

    # Postgres dialect sketch (dialect-seam §7.1). Specified at the interface level;
    # full conformance is downstream (the SQLite corpus is the gate here).
    class Postgres < Base
      def name
        "postgres"
      end

      def quote(identifier)
        %("#{identifier.gsub('"', '""')}")
      end

      def placeholder(index)
        "$#{index}"
      end

      def param_style
        ParamStyle::POSITIONAL_NUMBERED
      end

      # The Postgres-typed DDL, matching the certified Go Tier-1 spelling: BIGINT
      # GENERATED ALWAYS AS IDENTITY, TIMESTAMP DEFAULT CURRENT_TIMESTAMP, and only
      # record_key carries the §11 width-1024 cap. file_name (the PK) is VARCHAR(255)
      # so it never approaches the index-key-length ceiling.
      def metadata_ddl
        [
          <<~SQL.strip,
            CREATE TABLE IF NOT EXISTS sprout_checksum (
                file_name VARCHAR(255) PRIMARY KEY,
                checksum VARCHAR(32) NOT NULL,
                applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
            )
          SQL
          <<~SQL.strip
            CREATE TABLE IF NOT EXISTS sprout_history (
                id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
                file_name VARCHAR(255) NOT NULL,
                table_name VARCHAR(255) NOT NULL,
                record_key VARCHAR(1024) NOT NULL,
                action VARCHAR(32) NOT NULL,
                applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
            )
          SQL
        ]
      end
    end

    # MySQL dialect sketch (dialect-seam §7.2). Backtick quoting is the only quote
    # character that differs across the target dialects.
    class MySQL < Base
      def name
        "mysql"
      end

      def quote(identifier)
        "`#{identifier.gsub('`', '``')}`"
      end

      def placeholder(_index)
        "?"
      end

      def param_style
        ParamStyle::POSITIONAL_ANONYMOUS
      end

      # The MySQL-typed DDL, matching the certified Go Tier-1 spelling: BIGINT
      # AUTO_INCREMENT, DATETIME (not bare TIMESTAMP — avoids the implicit ON UPDATE
      # trap), and only record_key carries the §11 width-1024 cap. file_name (the PK)
      # is VARCHAR(255): a VARCHAR(1024) PK exceeds MySQL's utf8mb4 index-key-length
      # ceiling (3072 bytes), so the wide width stays on the non-indexed record_key.
      def metadata_ddl
        [
          <<~SQL.strip,
            CREATE TABLE IF NOT EXISTS sprout_checksum (
                file_name VARCHAR(255) PRIMARY KEY,
                checksum VARCHAR(32) NOT NULL,
                applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
            )
          SQL
          <<~SQL.strip
            CREATE TABLE IF NOT EXISTS sprout_history (
                id BIGINT AUTO_INCREMENT PRIMARY KEY,
                file_name VARCHAR(255) NOT NULL,
                table_name VARCHAR(255) NOT NULL,
                record_key VARCHAR(1024) NOT NULL,
                action VARCHAR(32) NOT NULL,
                applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
            )
          SQL
        ]
      end
    end
  end
end
