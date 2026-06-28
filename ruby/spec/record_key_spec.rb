# frozen_string_literal: true

require "spec_helper"

RSpec.describe Sprout::RecordKey do
  describe ".serialize" do
    it "emits canonical JSON for a single key" do
      expect(described_class.serialize({ "code" => "electronics" })).to eq('{"code":"electronics"}')
    end

    it "emits composite keys in declaration order, not sorted" do
      identity = {}
      identity["tenant_id"] = "acme"
      identity["code"] = "electronics"
      expect(described_class.serialize(identity)).to eq('{"tenant_id":"acme","code":"electronics"}')
    end

    it "does not sort keys (b before a stays b before a)" do
      identity = {}
      identity["b"] = "1"
      identity["a"] = "2"
      expect(described_class.serialize(identity)).to eq('{"b":"1","a":"2"}')
    end

    it "emits numbers in JSON numeric form" do
      expect(described_class.serialize({ "id" => 1 })).to eq('{"id":1}')
    end

    it "is canonical JSON, not Ruby Hash#inspect" do
      result = described_class.serialize({ "code" => "x" })
      expect(result).not_to include("=>")
      expect(result).not_to include(" ")
    end
  end
end
