# frozen_string_literal: true

require "spec_helper"
require_relative "conformance/runner"

# One example per /conformance case. The gem "passes the corpus" iff every case
# passes both the first apply (four-surface diff) and the second apply
# (idempotency). Cases 12/13/14 are the bug-catchers that bite on the second apply.
RSpec.describe "Sprout conformance corpus" do
  Conformance.case_dirs.each do |case_dir|
    name = File.basename(case_dir)

    it "case #{name} passes both applies" do
      expect { Conformance::Runner.new(case_dir).run }.not_to raise_error
    end
  end
end
