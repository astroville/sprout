# frozen_string_literal: true

module Sprout
  # Base class for every Sprout error.
  class Error < StandardError; end

  # --- Load-time hard errors (format.md §4, §13.5) ---
  #
  # These are raised during discovery/parse, BEFORE any apply, and abort the whole
  # run. They mirror the Java/Go reference engines' parse-time throws.

  # Raised when an entry's action, after lowercasing, is not one of
  # upsert/create/delete/ensure_absent (format.md §4.1.6).
  class UnknownActionError < Error; end

  # Raised when an entry's `key` is not a string or a list of strings
  # (format.md §4.1.1).
  class BadKeyTypeError < Error; end

  # Raised when `dependsOn` forms a cycle (format.md §13.5).
  class DependencyCycleError < Error; end

  # Raised when a `dependsOn` target is not present in the loaded set of files
  # (format.md §13.5).
  class MissingDependencyError < Error; end

  # Raised when a seed file's structure is malformed (root not a mapping, `seed`
  # not a mapping, a table value not a list, etc.).
  class MalformedSeedError < Error; end

  # Raised when schema pre-validation is requested but the `json_schemer` gem is
  # not installed.
  class MissingGemError < Error; end

  # Raised when a parsed seed file fails JSON-Schema pre-validation.
  class SchemaValidationError < Error; end

  # Raised when no usable adapter can be derived for the given connection.
  class UnsupportedConnectionError < Error; end

  # --- Entry-level hard failures (become Outcome FAILED -> file rollback, §10) ---
  #
  # Unlike the load-time errors above, these are caught per-entry and reported as a
  # FAILED outcome; the file's transaction rolls back.

  # A name listed in `key` is not present in `data` for an upsert/create entry
  # (format.md §4.1.2).
  class MissingKeyFieldError < Error
    attr_reader :table, :field

    def initialize(table, field)
      @table = table
      @field = field
      super("sprout: key field #{field.inspect} not found in data for table #{table.inspect}")
    end
  end

  # An FK directive's lookup matched no row (format.md §8).
  class FKNotFoundError < Error
    attr_reader :table, :criteria

    def initialize(table, criteria)
      @table = table
      @criteria = criteria
      super("sprout: referenced row not found in #{table.inspect} matching #{criteria.inspect}")
    end
  end

  # An FK directive criterion value is itself a map or list (format.md §8).
  class NonScalarCriterionError < Error
    attr_reader :table, :field

    def initialize(table, field)
      @table = table
      @field = field
      super("sprout: non-scalar FK criterion #{field.inspect} for lookup table #{table.inspect}")
    end
  end
end
