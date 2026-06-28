# frozen_string_literal: true

require_relative "lib/sprout/version"

Gem::Specification.new do |spec|
  spec.name = "sprout"
  spec.version = Sprout::VERSION
  spec.authors = ["Sprout"]
  spec.summary = "Idempotent, declarative YAML database seeding — the Ruby Sprout engine."
  spec.description = <<~DESC
    Sprout applies declarative YAML seed files to a relational database
    idempotently, with change-tracking, checksum-based file skipping, and
    dependsOn ordering. It is a native Ruby implementation of the cross-language
    Sprout seed format (/spec/format.md), running the same seed corpus as the
    Java/Go/Rust/TS engines. The host app owns its DB connection; Sprout borrows
    it. A driver-agnostic core runs over the raw sqlite3/pg/mysql2 gems; an
    optional ActiveRecord adapter is a soft dependency.
  DESC
  spec.license = "MIT"
  spec.homepage = "https://github.com/sprout/sprout"
  spec.required_ruby_version = ">= 3.1"
  spec.metadata = { "rubygems_mfa_required" => "true" }

  spec.files = Dir["lib/**/*.rb", "README.md"]
  spec.require_paths = ["lib"]

  # bigdecimal is the spine of §6 numeric value-equality. It became a bundled gem
  # (rather than default) in Ruby 3.4, so declare it explicitly to be safe.
  spec.add_dependency "bigdecimal", ">= 3.0"

  # Driver gems (sqlite3, pg, mysql2), activerecord, and json_schemer are NOT
  # runtime dependencies — they are brought by the host app / required lazily.
  spec.add_development_dependency "rspec", "~> 3.0"
  spec.add_development_dependency "sqlite3", ">= 1.6"
  # Native Postgres/MySQL drivers exercised only by the live conformance harnesses.
  spec.add_development_dependency "pg", "~> 1.5"
  spec.add_development_dependency "mysql2", "~> 0.5"
end
