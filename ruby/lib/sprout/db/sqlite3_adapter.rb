# frozen_string_literal: true

require "bigdecimal"

require_relative "adapter"
require_relative "../dialect"

module Sprout
  module DB
    # SQLite3Adapter is the conformance-target adapter over the raw `sqlite3` gem.
    # It accepts a host-owned SQLite3::Database and never opens or closes it.
    #
    # Transactions are issued as explicit BEGIN/COMMIT/ROLLBACK rather than via the
    # gem's #transaction helper, so the engine controls the per-file boundary
    # (format.md §10) and can capture/restore the caller's autocommit mode.
    class SQLite3Adapter < Adapter
      def initialize(connection, dialect: Dialect::Sqlite.new)
        @db = connection
        @dialect = dialect
        # Return rows as Hash{column_name => value} so the engine can fold column
        # names to lowercase for §7 lookups.
        @db.results_as_hash = true
      end

      attr_reader :dialect

      def exec_query(sql, binds = [])
        @db.execute(sql, bind_values(binds))
      end

      def exec_update(sql, binds = [])
        @db.execute(sql, bind_values(binds))
      end

      def begin!
        @db.execute("BEGIN")
      end

      def commit!
        @db.execute("COMMIT")
      end

      def rollback!
        @db.execute("ROLLBACK")
      end

      private

      # bind_values coerces values the engine produces into types the sqlite3 gem
      # binds. BigDecimal (a stored decimal canonicalized by the comparator, or a
      # resolved FK id) is not a native sqlite3 bind type; bind it as a string so
      # SQLite's NUMERIC affinity stores it as a number. Other scalars pass through.
      def bind_values(binds)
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
  end
end
