# frozen_string_literal: true

require "bigdecimal"
require "mysql2"

require_relative "adapter"
require_relative "../dialect"

module Sprout
  module DB
    # Mysql2Adapter is the native-MySQL adapter over the raw `mysql2` gem. It accepts a
    # host-owned Mysql2::Client and never opens or closes it.
    #
    # MySQL uses positional-ANONYMOUS binds (?), supplied by the engine through
    # Dialect::MySQL#placeholder, and they reach the wire via prepared statements
    # (Mysql2::Client#prepare + Statement#execute). Transactions are explicit
    # BEGIN/COMMIT/ROLLBACK so the engine owns the per-file boundary (format.md §10).
    #
    # Scan-type handling (the §6 BigDecimal value-equality hazard): with
    # cast: true (the default) the mysql2 prepared-statement path returns DECIMAL(10,2)
    # as BigDecimal and BIGINT AUTO_INCREMENT id as Integer. The engine's §6 comparator
    # (Equality.to_big_decimal) already handles BigDecimal directly, so DECIMAL
    # value-equality is exact; the Integer identity satisfies the $auto presence check.
    class Mysql2Adapter < Adapter
      def initialize(connection, dialect: Dialect::MySQL.new)
        @client = connection
        @dialect = dialect
      end

      attr_reader :dialect

      # exec_query runs a parameterized SELECT through a prepared statement (? binds)
      # and returns Array<Hash{col => value}>. as: :hash yields column-keyed rows;
      # cast: true types DECIMAL as BigDecimal and BIGINT as Integer (the §6 path).
      def exec_query(sql, binds = [])
        stmt = @client.prepare(sql)
        result = stmt.execute(*bind_values(binds), as: :hash, cast: true)
        # A SELECT yields a Mysql2::Result (enumerable of row hashes); materialize it
        # before the statement is closed.
        rows = result.nil? ? [] : result.to_a
        stmt.close
        rows
      end

      # exec_update runs a parameterized INSERT/UPDATE/DELETE/DDL through a prepared
      # statement. DDL (CREATE TABLE) carries no binds. Return value is unused.
      def exec_update(sql, binds = [])
        stmt = @client.prepare(sql)
        stmt.execute(*bind_values(binds))
        stmt.close
        nil
      end

      def begin!
        @client.query("BEGIN")
      end

      def commit!
        @client.query("COMMIT")
      end

      def rollback!
        @client.query("ROLLBACK")
      end

      private

      # bind_values coerces engine-produced values into what the mysql2 prepared-
      # statement binder accepts. A BigDecimal (a canonicalized decimal or a resolved
      # FK id) is sent as a scale-preserving string so MySQL parses it into the column
      # type exactly (no float rounding); other scalars and nil pass through.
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
