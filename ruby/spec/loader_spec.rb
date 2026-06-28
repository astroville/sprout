# frozen_string_literal: true

require "spec_helper"

RSpec.describe Sprout::Loader do
  describe ".checksum" do
    it "is MD5 over LF-normalized bytes, lowercase hex" do
      lf = "a:\n  b: 1\n"
      crlf = "a:\r\n  b: 1\r\n"
      cr = "a:\r  b: 1\r"
      expect(described_class.checksum(lf)).to eq(described_class.checksum(crlf))
      expect(described_class.checksum(lf)).to eq(described_class.checksum(cr))
      expect(described_class.checksum(lf)).to match(/\A[0-9a-f]{32}\z/)
    end

    it "differs when content (not just line endings) differs" do
      expect(described_class.checksum("a: 1\n")).not_to eq(described_class.checksum("a: 2\n"))
    end
  end

  describe ".derive_name" do
    it "strips a trailing .yaml/.yml" do
      expect(described_class.derive_name("V01_seed.yaml")).to eq("V01_seed")
      expect(described_class.derive_name("V01_seed.yml")).to eq("V01_seed")
      expect(described_class.derive_name("seeds.list")).to eq("seeds.list")
    end
  end

  describe ".read_manifest" do
    it "trims and skips blank and # comment lines" do
      manifest = "# comment\n\n  V01.yaml \nV02.yaml\n"
      expect(described_class.read_manifest(manifest)).to eq(["V01.yaml", "V02.yaml"])
    end
  end

  describe "key type validation (§4.1.1)" do
    def parse(yaml)
      described_class.load_from_content(["t.yaml"], { "t.yaml" => yaml })
    end

    it "accepts a string key" do
      expect { parse("seed:\n  t:\n    - key: code\n      data:\n        code: a\n") }.not_to raise_error
    end

    it "accepts a list-of-strings key" do
      expect { parse("seed:\n  t:\n    - key: [a, b]\n      data:\n        a: 1\n        b: 2\n") }.not_to raise_error
    end

    it "rejects a mapping key as a load-time hard error" do
      expect { parse("seed:\n  t:\n    - key: {col: code}\n      data:\n        code: a\n") }
        .to raise_error(Sprout::BadKeyTypeError)
    end
  end

  describe "action parsing (§4.1.4/§4.1.6)" do
    def parse(yaml)
      described_class.load_from_content(["t.yaml"], { "t.yaml" => yaml })
    end

    it "rejects an unknown action as a load-time hard error" do
      expect { parse("seed:\n  t:\n    - action: frobnicate\n      key: code\n      data:\n        code: a\n") }
        .to raise_error(Sprout::UnknownActionError)
    end

    it "folds ensure_absent into delete" do
      files = parse("seed:\n  t:\n    - action: ensure_absent\n      match:\n        code: a\n")
      expect(files.first.entries.first.action).to eq(:delete)
    end
  end

  describe "dependency ordering (§13.5)" do
    it "raises on a missing dependency" do
      yaml = "dependsOn:\n  - nope\nseed:\n  t:\n    - key: c\n      data:\n        c: a\n"
      expect { described_class.load_from_content(["a.yaml"], { "a.yaml" => yaml }) }
        .to raise_error(Sprout::MissingDependencyError)
    end
  end
end
