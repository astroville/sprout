# frozen_string_literal: true

require "spec_helper"
require_relative "conformance/runner"

# Live Postgres conformance — runs the SAME 18 cases under /conformance/cases
# against a REAL local Postgres over the `pg` gem, reusing Conformance::Runner and
# its comparator verbatim. Per case: drop the case + metadata tables, reload
# schema.postgres.sql, apply the seeds via the engine with Dialect::Postgres over
# PgAdapter ($N exec_params), diff the four surfaces against the SAME expected.yaml,
# then assert second-apply idempotency.
#
# Guarded: if the pg gem is missing or the server is unreachable the suite SKIPS
# with a clear message (PostgresBackend.available? returns [false, reason]). In this
# environment (local trust-auth Postgres, DB sprout_conformance_ruby) it MUST run and
# pass 18/18, identical to the SQLite result. Override via SPROUT_PG_DSN or the
# discrete SPROUT_PG_* env vars.
RSpec.describe "Sprout conformance corpus (live Postgres)" do
  available, reason = Conformance::PostgresBackend.available?

  if available
    Conformance.case_dirs.each do |case_dir|
      name = File.basename(case_dir)

      it "case #{name} passes both applies on real Postgres" do
        backend = Conformance::PostgresBackend.new
        expect { Conformance::Runner.new(case_dir, backend).run }.not_to raise_error
      end
    end

    # Driver probe: pin the concrete pg scan types so a future gem change that breaks
    # §6 decimal value-equality (case 13) or the $auto identity presence check fails
    # loudly here. With PG::BasicTypeMapForResults a NUMERIC scans as BigDecimal and a
    # BIGINT identity as Integer; the §6 comparator equates the decimal to "1300.00",
    # "1300", and "1.3e3".
    it "pg returns NUMERIC as a numeric type and BIGINT identity as Integer" do
      conn = PG.connect(Conformance::PostgresBackend.conninfo)
      type_map = PG::BasicTypeMapForResults.new(conn)

      res = conn.exec("SELECT CAST('1300.00' AS DECIMAL(10,2)) AS price")
      res.type_map = type_map
      num = res.to_a.first["price"]
      res.clear
      expect(num).to be_a(Numeric)
      ["1300.00", "1300", "1.3e3"].each do |form|
        expect(Sprout::Equality.value_equal?(num, form)).to be(true), "§6: #{form} should equal pg NUMERIC #{num.inspect}"
      end

      res = conn.exec("SELECT CAST(42 AS BIGINT) AS id")
      res.type_map = type_map
      id = res.to_a.first["id"]
      res.clear
      expect(id).to be_a(Integer)
    ensure
      conn&.close
    end
  else
    it "is skipped because Postgres is unreachable" do
      skip "live Postgres conformance skipped: #{reason}"
    end
  end
end
