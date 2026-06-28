# frozen_string_literal: true

require "json"

module Sprout
  # RecordKey serializes an entry's identity into canonical JSON per format.md
  # §11.2: a JSON object, no insignificant whitespace, keys in DECLARATION order
  # (NOT sorted), string values double-quoted with JSON escaping, numbers in JSON
  # numeric form.
  module RecordKey
    module_function

    # serialize takes an identity Hash built in declaration order. Ruby Hashes
    # preserve insertion order, and JSON.generate emits keys in that order with no
    # insignificant whitespace, so the result byte-matches what Java/Go/Rust/TS
    # emit (e.g. {"code":"electronics"} / {"tenant_id":"acme","code":"x"}).
    #
    # The identity MUST already be a declaration-ordered Hash; this method does NOT
    # sort keys.
    def serialize(identity)
      JSON.generate(identity)
    end
  end
end
