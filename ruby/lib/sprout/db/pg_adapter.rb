# frozen_string_literal: true

require "bigdecimal"
require "pg"

require_relative "adapter"
require_relative "../dialect"

module Sprout
  module DB
    # PgAdapter is the native-Postgres adapter over the raw `pg` gem. It accepts a
    # host-owned PG::Connection and never opens or closes it.
    #
    # Postgres uses positional-NUMBERED binds ($N), supplied by the engine through
    # Dialect::Postgres#placeholder, and they reach the wire via PG::Connection#exec_params.
    # Transactions are explicit BEGIN/COMMIT/ROLLBACK so the engine owns the per-file
    # boundary (format.md §10).
    #
    # Scan-type handling (the §6 BigDecimal value-equality hazard): with no type-map
    # the pg gem returns EVERY column as a String — NUMERIC(10,2) as "1300.00", BIGINT
    # identity as "42". The engine's §6 comparator (Equality.to_big_decimal) coerces a
    # numeric-looking String on the numeric path, so a DECIMAL returned as text equates
    # to a YAML number. Identity columns come back as Integer because we install
    # PG::BasicTypeMapForResults, which maps NUMERIC -> BigDecimal and int8/int4 ->
    # Integer; the numeric path then sees BigDecimal vs YAML number (both numeric), and
    # the $auto presence assertion sees a real Integer id.
    class PgAdapter < Adapter
      def initialize(connection, dialect: Dialect::Postgres.new)
        @conn = connection
        @dialect = dialect
        # Map result columns to Ruby types: NUMERIC -> BigDecimal, int8/int4 -> Integer,
        # bool -> true/false, everything else -> String. This makes DECIMAL value-equality
        # exact (BigDecimal vs YAML number, both numeric per §6) and gives identity
        # columns a real Integer for the $auto presence check, instead of "1300.00"/"42"
        # text. Built once per connection and cached on the adapter.
        @type_map = PG::BasicTypeMapForResults.new(connection)
      end

      attr_reader :dialect

      # exec_query runs a parameterized SELECT via exec_params ($N binds) and returns
      # Array<Hash{col => value}> with values typed by @type_map.
      def exec_query(sql, binds = [])
        res = @conn.exec_params(sql, bind_values(binds))
        res.type_map = @type_map
        rows = res.to_a
        res.clear
        rows
      end

      # exec_update runs a parameterized INSERT/UPDATE/DELETE/DDL via exec_params.
      # DDL statements carry no binds; exec_params with an empty bind list is fine.
      def exec_update(sql, binds = [])
        res = @conn.exec_params(sql, bind_values(binds))
        res.clear
        nil
      end

      def begin!
        @conn.exec("BEGIN")
      end

      def commit!
        @conn.exec("COMMIT")
      end

      def rollback!
        @conn.exec("ROLLBACK")
      end

      private

      # bind_values coerces the values the engine produces into the textual params the
      # pg gem sends. exec_params binds everything as text by default; a BigDecimal (a
      # canonicalized decimal or a resolved FK id) must be sent as a scale-preserving
      # string so Postgres parses it into the column type exactly. nil binds as SQL NULL.
      def bind_values(binds)
        binds.map do |v|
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
    end
  end
end
