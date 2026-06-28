# frozen_string_literal: true

module Sprout
  module DB
    # Adapter is the tiny driver-agnostic port the engine depends on — the Ruby
    # analogue of Java's JDBC Connection being the only DB type the engine knows.
    # The engine never touches a raw driver; it talks only to this surface.
    #
    # Concrete adapters (SQLite3Adapter, and a future ActiveRecordAdapter) implement
    # these operations over a host-owned connection. Sprout never opens or closes the
    # connection; it borrows it.
    class Adapter
      # exec_query runs a parameterized SELECT and returns Array<Hash{col=>value}>,
      # column keys as the driver returns them (the engine lowercases for §7).
      def exec_query(_sql, _binds = [])
        raise NotImplementedError
      end

      # exec_update runs a parameterized INSERT/UPDATE/DELETE/DDL. Return value is
      # unused by the engine.
      def exec_update(_sql, _binds = [])
        raise NotImplementedError
      end

      # begin!/commit!/rollback! bound one per-file transaction (format.md §10).
      def begin!
        raise NotImplementedError
      end

      def commit!
        raise NotImplementedError
      end

      def rollback!
        raise NotImplementedError
      end

      # The dialect seam for this adapter (quote/placeholder/metadata_ddl/name).
      def dialect
        raise NotImplementedError
      end
    end
  end
end
