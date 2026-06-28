# frozen_string_literal: true

require_relative "errors"

module Sprout
  # Validator is the OPTIONAL JSON-Schema pre-validation of parsed seed files
  # against /spec/seed-file.schema.json (the artifact of seed-json-schema). It is
  # opt-in (Sprout.apply(..., validate: true)) and depends on the `json_schemer`
  # soft dependency, required lazily so the gem has no hard schema dep.
  module Validator
    module_function

    # Default location of the schema relative to this gem's checkout: the sibling
    # /spec directory in the Sprout monorepo. Callers may override.
    DEFAULT_SCHEMA_PATH = File.expand_path("../../../../spec/seed-file.schema.json", __FILE__)

    # validate! checks one parsed seed document against the schema. A violation is a
    # load-time hard error (consistent with format.md's load-time hard-error class).
    # Missing json_schemer with validation requested raises MissingGemError.
    def validate!(name, doc, schema_path: DEFAULT_SCHEMA_PATH)
      schemer = schemer_for(schema_path)
      errors = schemer.validate(doc).to_a
      return if errors.empty?

      pointers = errors.map { |e| e["data_pointer"].to_s.empty? ? "/" : e["data_pointer"] }.uniq
      raise SchemaValidationError,
            "sprout: #{name}: schema validation failed at #{pointers.join(", ")}"
    end

    def schemer_for(schema_path)
      require "json_schemer"
    rescue LoadError
      raise MissingGemError,
            "sprout: schema validation requires the `json_schemer` gem; add it to your Gemfile"
    else
      unless File.file?(schema_path)
        raise MissingGemError, "sprout: seed-file schema not found at #{schema_path}"
      end

      JSONSchemer.schema(JSON.parse(File.read(schema_path)))
    end
  end
end
