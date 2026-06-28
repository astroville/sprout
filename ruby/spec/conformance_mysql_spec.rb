# frozen_string_literal: true

require "spec_helper"
require_relative "conformance/runner"

# Live MySQL conformance — runs the SAME 18 cases under /conformance/cases against a
# REAL local MySQL over the `mysql2` gem, reusing Conformance::Runner and its
# comparator verbatim. Per case: drop the case + metadata tables (FK checks disabled
# during the drop), reload schema.mysql.sql, apply the seeds via the engine with
# Dialect::MySQL over Mysql2Adapter (prepared statements, ? binds), diff the four
# surfaces against the SAME expected.yaml, then assert second-apply idempotency.
#
# Guarded: if the mysql2 gem is missing or the server is unreachable the suite SKIPS
# with a clear message (Mysql2Backend.available? returns [false, reason]). In this
# environment (local no-password root MySQL, DB sprout_conformance_ruby) it MUST run
# and pass 18/18, identical to the SQLite/Postgres result. Override via
# SPROUT_MYSQL_DSN or the discrete SPROUT_MYSQL_* env vars.
RSpec.describe "Sprout conformance corpus (live MySQL)" do
  available, reason = Conformance::Mysql2Backend.available?

  if available
    Conformance.case_dirs.each do |case_dir|
      name = File.basename(case_dir)

      it "case #{name} passes both applies on real MySQL" do
        backend = Conformance::Mysql2Backend.new
        expect { Conformance::Runner.new(case_dir, backend).run }.not_to raise_error
      end
    end

    # Driver probe: pin the concrete mysql2 prepared-statement scan types so a future
    # gem change that breaks §6 decimal value-equality (case 13) or the $auto identity
    # presence check fails loudly here. With cast: true a DECIMAL scans as BigDecimal
    # and a BIGINT AUTO_INCREMENT id as Integer; the §6 comparator equates the decimal
    # to "1300.00", "1300", and "1.3e3".
    it "mysql2 returns DECIMAL as a numeric type and BIGINT identity as Integer" do
      client = Mysql2::Client.new(Conformance::Mysql2Backend.connect_opts)

      stmt = client.prepare("SELECT CAST('1300.00' AS DECIMAL(10,2)) AS price")
      num = stmt.execute(as: :hash, cast: true).to_a.first["price"]
      stmt.close
      expect(num).to be_a(Numeric)
      ["1300.00", "1300", "1.3e3"].each do |form|
        expect(Sprout::Equality.value_equal?(num, form)).to be(true), "§6: #{form} should equal mysql DECIMAL #{num.inspect}"
      end

      client.query("DROP TABLE IF EXISTS sprout_probe")
      client.query("CREATE TABLE sprout_probe (id BIGINT AUTO_INCREMENT PRIMARY KEY, v VARCHAR(8))")
      client.query("INSERT INTO sprout_probe (v) VALUES ('x')")
      id = client.query("SELECT id FROM sprout_probe", as: :hash, cast: true).to_a.first["id"]
      client.query("DROP TABLE IF EXISTS sprout_probe")
      expect(id).to be_a(Integer)
    ensure
      client&.close
    end
  else
    it "is skipped because MySQL is unreachable" do
      skip "live MySQL conformance skipped: #{reason}"
    end
  end
end
