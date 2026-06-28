# frozen_string_literal: true

require "digest"
require "yaml"

require_relative "errors"

module Sprout
  # SeedEntry is one parsed entry in document order. `data` and `match` are ordered
  # Hashes (Psych/Ruby preserve insertion order). `key_fields` holds the identity
  # column names in declaration order (empty for delete, which uses `match`).
  SeedEntry = Struct.new(:table, :action, :key_fields, :data, :match, keyword_init: true)

  # SeedFile is a parsed seed file. `entries` are in document order (tables in
  # mapping order, entries within a table in list order).
  SeedFile = Struct.new(:name, :checksum, :depends_on, :entries, keyword_init: true)

  # Loader discovers, parses, checksums, and topo-orders seed files. It is the
  # source-agnostic core: #load_from_content takes a name->bytes map (the
  # conformance-harness entry point) and #load_from_dir reads a directory.
  module Loader
    module_function

    YAML_EXT = /\.ya?ml\z/.freeze

    # derive_name strips a trailing .yaml/.yml extension (format.md §13.2).
    def derive_name(file_name)
      file_name.sub(YAML_EXT, "")
    end

    # checksum computes MD5 over LF-normalized RAW bytes, lowercase hex
    # (format.md §12). The input MUST be raw bytes (File.binread), not transcoded
    # text and not re-serialized YAML.
    def checksum(content)
      Digest::MD5.hexdigest(normalize_line_endings(content))
    end

    # normalize_line_endings converts CRLF and lone CR to LF before hashing
    # (format.md §12). No other byte is altered.
    def normalize_line_endings(content)
      content.gsub(/\r\n?/, "\n")
    end

    # read_manifest parses seeds.list as UTF-8 lines: trim, skip blank and
    # #-comment lines (format.md §13.1).
    def read_manifest(content)
      content.each_line.filter_map do |line|
        trimmed = line.strip
        next if trimmed.empty? || trimmed.start_with?("#")

        trimmed
      end
    end

    # load_from_dir reads seeds.list and the named seed files from a directory on
    # disk, then topo-orders them. A missing manifest yields [] (no-op apply,
    # format.md §13.1). Bytes are read with File.binread so the checksum is
    # byte-faithful.
    def load_from_dir(dir, validate: false)
      manifest_path = File.join(dir, "seeds.list")
      return [] unless File.file?(manifest_path)

      file_names = read_manifest(File.binread(manifest_path))
      return [] if file_names.empty?

      content_by_name = {}
      file_names.each do |file_name|
        path = File.join(dir, file_name)
        raise MalformedSeedError, "sprout: seed file not found: #{file_name}" unless File.file?(path)

        content_by_name[file_name] = File.binread(path)
      end
      load_from_content(file_names, content_by_name, validate: validate)
    end

    # load_from_content parses raw seed-file bytes keyed by manifest filename, then
    # topo-orders them. `file_names` gives manifest order for the tie-break.
    def load_from_content(file_names, content_by_name, validate: false)
      files_by_name = {}
      order = []
      file_names.each do |file_name|
        content = content_by_name.fetch(file_name) do
          raise MalformedSeedError, "sprout: content not provided for #{file_name.inspect}"
        end
        name = derive_name(file_name)
        sf = parse_seed_file(name, checksum(content), content, validate: validate)
        order << name unless files_by_name.key?(name)
        files_by_name[name] = sf
      end
      resolve_dependency_order(order, files_by_name)
    end

    # resolve_dependency_order runs a depth-first topological sort over dependsOn,
    # seeded in manifest order so independent files keep manifest order
    # (format.md §13.4). Cycles and missing dependencies are hard errors (§13.5).
    def resolve_dependency_order(order, files_by_name)
      result = []
      visited = {}
      visiting = {}

      visit = lambda do |name|
        next if visited[name]
        raise DependencyCycleError, "sprout: circular dependency in seed files: #{name}" if visiting[name]

        file = files_by_name[name]
        raise MissingDependencyError, "sprout: seed file dependency not found: #{name}" unless file

        visiting[name] = true
        file.depends_on.each { |dep| visit.call(dep) }
        visiting.delete(name)
        visited[name] = true
        result << file
      end

      order.each { |name| visit.call(name) }
      result
    end

    # parse_seed_file decodes a seed file's bytes into ordered structures. Psych's
    # mappings are Ruby Hashes, which preserve YAML document order, so table order,
    # entry order, and field order are document order for free.
    def parse_seed_file(name, sum, content, validate: false)
      doc = YAML.safe_load(content, permitted_classes: [], aliases: false)
      raise MalformedSeedError, "sprout: #{name}: root must be a mapping" unless doc.is_a?(Hash)

      Validator.validate!(name, doc) if validate

      depends_on = parse_depends_on(name, doc["dependsOn"])
      entries = parse_seed(name, doc["seed"])
      SeedFile.new(name: name, checksum: sum, depends_on: depends_on, entries: entries)
    end

    # parse_depends_on validates dependsOn is a list of strings (format.md §3.1).
    # An absent dependsOn is an empty list.
    def parse_depends_on(name, value)
      return [] if value.nil?
      unless value.is_a?(Array) && value.all? { |d| d.is_a?(String) }
        raise MalformedSeedError, "sprout: #{name}: dependsOn must be a list of strings"
      end

      value
    end

    # parse_seed walks the `seed` mapping in document order, building entries.
    # Unknown top-level keys are ignored (format.md §3.1) — only `seed` and
    # `dependsOn` are read.
    def parse_seed(name, seed)
      raise MalformedSeedError, "sprout: #{name}: seed is required and must be a mapping" unless seed.is_a?(Hash)

      entries = []
      seed.each do |table, entry_list|
        unless entry_list.is_a?(Array)
          raise MalformedSeedError, "sprout: #{name}: seed table #{table.inspect} must be a list of entries"
        end

        entry_list.each do |entry_node|
          entries << parse_entry(name, table, entry_node)
        end
      end
      entries
    end

    # parse_entry builds one SeedEntry. `action` matching is case-insensitive;
    # ensure_absent folds into delete. An unknown action and a bad `key` type are
    # load-time hard errors (format.md §4).
    def parse_entry(name, table, node)
      unless node.is_a?(Hash)
        raise MalformedSeedError, "sprout: #{name}: entry in table #{table.inspect} must be a mapping"
      end

      action_str = (node["action"] || "upsert").to_s
      action = parse_action(table, action_str)

      data = node.fetch("data", {})
      match = node.fetch("match", {})
      unless data.is_a?(Hash)
        raise MalformedSeedError, "sprout: #{name} table #{table.inspect}: data must be a mapping"
      end
      unless match.is_a?(Hash)
        raise MalformedSeedError, "sprout: #{name} table #{table.inspect}: match must be a mapping"
      end

      key_fields = action == :delete ? [] : parse_key(table, node["key"])

      SeedEntry.new(table: table, action: action, key_fields: key_fields, data: data, match: match)
    end

    # parse_action lowercases and maps the action string (format.md §4.1.4).
    def parse_action(table, action_str)
      case action_str.downcase
      when "upsert" then :upsert
      when "create" then :create
      when "delete", "ensure_absent" then :delete
      else
        raise UnknownActionError, "sprout: unknown seed action #{action_str.inspect} in table #{table.inspect}"
      end
    end

    # parse_key returns the identity column names. `key` MUST be a String or a list
    # of Strings; anything else is a load-time hard error (format.md §4.1.1).
    def parse_key(table, key)
      case key
      when String
        [key]
      when Array
        unless key.all? { |k| k.is_a?(String) }
          raise BadKeyTypeError, "sprout: key must be a string or list of strings (table #{table.inspect}): list contains a non-string"
        end

        key
      when nil
        raise BadKeyTypeError, "sprout: key must be a string or list of strings (table #{table.inspect}): key is missing"
      else
        raise BadKeyTypeError, "sprout: key must be a string or list of strings (table #{table.inspect}): got #{key.class}"
      end
    end
  end
end
