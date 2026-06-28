# frozen_string_literal: true

require "spec_helper"
require_relative "conformance/runner"

# One example per /conformance case, run against in-memory SQLite (the reference
# dialect). The gem "passes the corpus" iff every case passes both the first apply
# (four-surface diff) and the second apply (idempotency). Cases 12/13/14 are the
# bug-catchers that bite on the second apply.
#
# The Postgres and MySQL variants of this suite (conformance_postgres_spec.rb,
# conformance_mysql_spec.rb) run the SAME 18 cases against real local databases,
# diffing the SAME expected.yaml through the SAME Conformance::Runner.
RSpec.describe "Sprout conformance corpus (SQLite)" do
  Conformance.case_dirs.each do |case_dir|
    name = File.basename(case_dir)

    it "case #{name} passes both applies" do
      backend = Conformance::SqliteBackend.new
      expect { Conformance::Runner.new(case_dir, backend).run }.not_to raise_error
    end
  end
end
