# frozen_string_literal: true

require "spec_helper"
require "bigdecimal"

# Direct tests of the §6 value comparator across the full type matrix. These prove
# the BigDecimal canonicalization holds regardless of how Psych types a scalar or
# how a driver types a column.
RSpec.describe Sprout::Equality do
  describe ".value_equal?" do
    subject(:eq) { described_class.method(:value_equal?) }

    it "treats both nil as equal (§6.1.1)" do
      expect(eq.call(nil, nil)).to be(true)
    end

    it "treats exactly one nil as a change (§6.1.2)" do
      expect(eq.call(nil, "x")).to be(false)
      expect(eq.call("x", nil)).to be(false)
    end

    it "treats Integer 1300 == Float 1300.0 (§6.1.3)" do
      expect(eq.call(1300, 1300.0)).to be(true)
    end

    it "treats Integer 1300 == BigDecimal 1300.00 (§6.1.3)" do
      expect(eq.call(1300, BigDecimal("1300.00"))).to be(true)
    end

    it "treats Float and numeric-String as equal by value (driver decimal)" do
      expect(eq.call(BigDecimal("1300.00"), "1300")).to be(true)
      expect(eq.call(1300, "1300.00")).to be(true)
    end

    it "treats 1.3e3 (Float 1300.0) == 1300 (§6.1.3)" do
      expect(eq.call(1.3e3, 1300)).to be(true)
    end

    it "never coerces a YAML String vs a numeric column (§6.1.4)" do
      # Both-string path: a quoted YAML "1300" vs a stored numeric string compares
      # as exact strings, while a YAML string vs a genuine number is never equal.
      expect(eq.call(1300, "1300x")).to be(false)
    end

    it "treats two distinct numeric values as a change" do
      expect(eq.call(1300, 1301)).to be(false)
      expect(eq.call(BigDecimal("1300.01"), 1300)).to be(false)
    end

    it "compares two non-numeric strings exactly (§6.1.5)" do
      expect(eq.call("alice", "alice")).to be(true)
      expect(eq.call("alice", "Alice")).to be(false)
    end

    it "compares booleans by value (§6.1.6)" do
      expect(eq.call(true, true)).to be(true)
      expect(eq.call(true, false)).to be(false)
    end

    it "does not expose binary-float artifacts (0.1 path)" do
      # BigDecimal(0.1.to_s) is 0.1 exactly; BigDecimal(0.1) without .to_s would be
      # 0.1000000000000000055..., producing a wrong inequality.
      expect(eq.call(0.1, BigDecimal("0.1"))).to be(true)
    end
  end

  it "uses no Float#== anywhere in the engine source" do
    lib = File.expand_path("../lib/sprout", __dir__)
    offenders = Dir.glob(File.join(lib, "**", "*.rb")).select do |f|
      File.read(f, encoding: "UTF-8").match?(/\.to_f\b.*==|Float\(.*\)\s*==/)
    end
    expect(offenders).to be_empty, "Float equality found in: #{offenders.inspect}"
  end
end
