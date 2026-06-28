using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Security.Cryptography;
using System.Text.RegularExpressions;
using YamlDotNet.RepresentationModel;

namespace Sprout;

/// <summary>Parsed entry action; <c>ensure_absent</c> folds into <see cref="Delete"/>.</summary>
internal enum SeedAction
{
    Upsert,
    Create,
    Delete,
}

/// <summary>One parsed entry in document order.</summary>
internal sealed class SeedEntry
{
    public string Table { get; init; } = "";
    public SeedAction Action { get; init; } = SeedAction.Upsert;
    public IReadOnlyList<string> KeyFields { get; init; } = Array.Empty<string>();
    public OrderedMap Data { get; init; } = new();
    public OrderedMap Match { get; init; } = new();
}

/// <summary>A parsed seed file; entries are in document order.</summary>
internal sealed class SeedFile
{
    public string Name { get; init; } = "";
    public string Checksum { get; init; } = "";
    public IReadOnlyList<string> DependsOn { get; init; } = Array.Empty<string>();
    public List<SeedEntry> Entries { get; } = new();
}

internal static class Loader
{
    private static readonly Regex YamlExtRegex = new(@"\.ya?ml$", RegexOptions.Compiled);

    /// <summary>Strips a trailing <c>.yaml</c>/<c>.yml</c> extension (format.md §13.2).</summary>
    public static string DeriveName(string fileName) => YamlExtRegex.Replace(fileName, "");

    /// <summary>MD5 over LF-normalized raw bytes, lowercase hex (format.md §12).</summary>
    public static string Checksum(byte[] content)
    {
        var normalized = NormalizeLineEndings(content);
        var hash = MD5.HashData(normalized);
        return Convert.ToHexString(hash).ToLowerInvariant();
    }

    /// <summary>
    /// Convert every CRLF and lone CR to LF on the raw byte stream, before YAML parse
    /// (format.md §12). Operating on bytes (not a decoded string) keeps encoding from
    /// perturbing the digest.
    /// </summary>
    private static byte[] NormalizeLineEndings(byte[] content)
    {
        var output = new List<byte>(content.Length);
        for (var i = 0; i < content.Length; i++)
        {
            var b = content[i];
            if (b == (byte)'\r')
            {
                // CRLF: skip the following LF (the LF is appended below); lone CR: emit LF.
                output.Add((byte)'\n');
                if (i + 1 < content.Length && content[i + 1] == (byte)'\n')
                {
                    i++;
                }
            }
            else
            {
                output.Add(b);
            }
        }
        return output.ToArray();
    }

    /// <summary>
    /// Parse <c>seeds.list</c> as UTF-8 lines: trim, skip blank and #-comment lines
    /// (format.md §13.1). Parsed by hand, not by YamlDotNet.
    /// </summary>
    public static List<string> ReadManifest(string content)
    {
        var result = new List<string>();
        using var reader = new StringReader(content);
        string? line;
        while ((line = reader.ReadLine()) != null)
        {
            var trimmed = line.Trim();
            if (trimmed.Length == 0 || trimmed[0] == '#')
            {
                continue;
            }
            result.Add(trimmed);
        }
        return result;
    }

    /// <summary>
    /// Resolve the seed source directory, read the manifest and seed files, and return
    /// topo-ordered files. A missing manifest yields no files (no-op apply, §13.1).
    /// </summary>
    public static List<SeedFile> LoadFromSource(SproutOptions options)
    {
        var dir = options.SourceDirectory ?? options.BasePath;
        var manifestPath = Path.Combine(dir, "seeds.list");
        if (!File.Exists(manifestPath))
        {
            return new List<SeedFile>();
        }

        var fileNames = ReadManifest(File.ReadAllText(manifestPath));
        if (fileNames.Count == 0)
        {
            return new List<SeedFile>();
        }

        var filesByName = new Dictionary<string, SeedFile>();
        var order = new List<string>();
        foreach (var fileName in fileNames)
        {
            var path = Path.Combine(dir, fileName);
            if (!File.Exists(path))
            {
                throw new SproutLoadException($"sprout: seed file not found: {fileName}");
            }
            var content = File.ReadAllBytes(path);
            var name = DeriveName(fileName);
            var seedFile = ParseSeedFile(name, Checksum(content), content);
            if (!filesByName.ContainsKey(name))
            {
                order.Add(name);
            }
            filesByName[name] = seedFile;
        }

        return ResolveDependencyOrder(order, filesByName);
    }

    /// <summary>
    /// Depth-first topological sort over <c>dependsOn</c>, seeded in manifest order so
    /// independent files keep manifest order (format.md §13.4). Cycles and missing
    /// dependencies are hard errors (§13.5).
    /// </summary>
    private static List<SeedFile> ResolveDependencyOrder(
        List<string> order, Dictionary<string, SeedFile> filesByName)
    {
        var result = new List<SeedFile>();
        var visited = new HashSet<string>();
        var visiting = new HashSet<string>();

        void Visit(string name)
        {
            if (visited.Contains(name))
            {
                return;
            }
            if (visiting.Contains(name))
            {
                throw new DependencyCycleException($"sprout: dependency cycle: {name}");
            }
            if (!filesByName.TryGetValue(name, out var file))
            {
                throw new MissingDependencyException($"sprout: missing dependency: {name}");
            }
            visiting.Add(name);
            foreach (var dep in file.DependsOn)
            {
                Visit(dep);
            }
            visiting.Remove(name);
            visited.Add(name);
            result.Add(file);
        }

        foreach (var name in order)
        {
            Visit(name);
        }
        return result;
    }

    /// <summary>
    /// Parse a seed file's bytes into ordered structures using YamlDotNet's
    /// representation model (<see cref="YamlStream"/>), which preserves document order.
    /// </summary>
    private static SeedFile ParseSeedFile(string name, string checksum, byte[] content)
    {
        var yaml = new YamlStream();
        using (var reader = new StringReader(System.Text.Encoding.UTF8.GetString(content)))
        {
            try
            {
                yaml.Load(reader);
            }
            catch (Exception ex)
            {
                throw new SproutLoadException($"sprout: parsing {name}: {ex.Message}", ex);
            }
        }

        var seedFile = new SeedFile { Name = name, Checksum = checksum };

        if (yaml.Documents.Count == 0)
        {
            throw new SproutLoadException($"sprout: {name}: empty document");
        }
        if (yaml.Documents[0].RootNode is not YamlMappingNode root)
        {
            throw new SproutLoadException($"sprout: {name}: root must be a mapping");
        }

        foreach (var pair in root.Children)
        {
            var key = ScalarValue(pair.Key);
            switch (key)
            {
                case "dependsOn":
                    seedFile = new SeedFile
                    {
                        Name = name,
                        Checksum = checksum,
                        DependsOn = ParseDependsOn(name, pair.Value),
                    };
                    break;
                case "seed":
                    ParseSeed(name, pair.Value, seedFile);
                    break;
                // Unknown top-level keys MUST be ignored (format.md §3.1).
            }
        }
        return seedFile;
    }

    private static List<string> ParseDependsOn(string name, YamlNode node)
    {
        if (node is not YamlSequenceNode seq)
        {
            throw new SproutLoadException($"sprout: {name}: dependsOn must be a list of strings");
        }
        return seq.Children.Select(ScalarValue).ToList();
    }

    private static void ParseSeed(string name, YamlNode seedNode, SeedFile seedFile)
    {
        if (seedNode is not YamlMappingNode seedMap)
        {
            throw new SproutLoadException($"sprout: {name}: seed must be a mapping");
        }
        foreach (var pair in seedMap.Children)
        {
            var table = ScalarValue(pair.Key);
            if (pair.Value is not YamlSequenceNode entriesNode)
            {
                throw new SproutLoadException(
                    $"sprout: {name}: seed table {table} must be a list of entries");
            }
            foreach (var entryNode in entriesNode.Children)
            {
                seedFile.Entries.Add(ParseEntry(name, table, entryNode));
            }
        }
    }

    private static SeedEntry ParseEntry(string name, string table, YamlNode entryNode)
    {
        if (entryNode is not YamlMappingNode entryMap)
        {
            throw new SproutLoadException(
                $"sprout: {name}: entry in table {table} must be a mapping");
        }

        YamlNode? keyNode = null;
        var actionStr = "upsert";
        var data = new OrderedMap();
        var match = new OrderedMap();

        foreach (var pair in entryMap.Children)
        {
            var field = ScalarValue(pair.Key);
            switch (field)
            {
                case "key":
                    keyNode = pair.Value;
                    break;
                case "action":
                    actionStr = ScalarValue(pair.Value);
                    break;
                case "data":
                    data = NodeToOrderedMap(name, table, "data", pair.Value);
                    break;
                case "match":
                    match = NodeToOrderedMap(name, table, "match", pair.Value);
                    break;
            }
        }

        var action = actionStr.ToLowerInvariant() switch
        {
            "upsert" => SeedAction.Upsert,
            "create" => SeedAction.Create,
            "delete" or "ensure_absent" => SeedAction.Delete,
            _ => throw new UnknownActionException(
                $"sprout: unknown action {actionStr} in table {table}"),
        };

        IReadOnlyList<string> keyFields = Array.Empty<string>();
        if (action != SeedAction.Delete)
        {
            keyFields = ParseKey(table, keyNode);
        }

        return new SeedEntry
        {
            Table = table,
            Action = action,
            KeyFields = keyFields,
            Data = data,
            Match = match,
        };
    }

    /// <summary>
    /// The identity column names. <c>key</c> MUST be a string or a list of strings;
    /// anything else is a load-time hard error (format.md §4.1.1).
    /// </summary>
    private static List<string> ParseKey(string table, YamlNode? keyNode)
    {
        if (keyNode is null)
        {
            throw new BadKeyTypeException($"sprout: bad key type (table {table}): key is missing");
        }
        switch (keyNode)
        {
            case YamlScalarNode scalar:
                if (scalar.Tag.IsEmpty || IsStringTag(scalar.Tag.Value))
                {
                    return new List<string> { scalar.Value ?? "" };
                }
                throw new BadKeyTypeException(
                    $"sprout: bad key type (table {table}): got {scalar.Tag.Value}");
            case YamlSequenceNode seq:
                var fields = new List<string>(seq.Children.Count);
                foreach (var item in seq.Children)
                {
                    if (item is not YamlScalarNode s || (!s.Tag.IsEmpty && !IsStringTag(s.Tag.Value)))
                    {
                        throw new BadKeyTypeException(
                            $"sprout: bad key type (table {table}): list contains a non-string");
                    }
                    fields.Add(s.Value ?? "");
                }
                return fields;
            default:
                throw new BadKeyTypeException($"sprout: bad key type (table {table})");
        }
    }

    private static bool IsStringTag(string tag) =>
        tag == "tag:yaml.org,2002:str" || tag == "!!str";

    /// <summary>
    /// Convert a YAML mapping node into an <see cref="OrderedMap"/> preserving
    /// declaration order. Nested mappings (FK directives, §8) become
    /// <see cref="Dictionary{TKey,TValue}"/> so the executor's FK type check keys on
    /// them; sequences become lists; scalars surface as their natural value.
    /// </summary>
    private static OrderedMap NodeToOrderedMap(string name, string table, string field, YamlNode node)
    {
        if (node is not YamlMappingNode map)
        {
            throw new SproutLoadException($"sprout: {name} table {table}: {field}: expected a mapping");
        }
        var result = new OrderedMap();
        foreach (var pair in map.Children)
        {
            result.Put(ScalarValue(pair.Key), NodeToValue(pair.Value));
        }
        return result;
    }

    private static object? NodeToValue(YamlNode node)
    {
        switch (node)
        {
            case YamlMappingNode map:
                var inner = new Dictionary<string, object?>();
                foreach (var pair in map.Children)
                {
                    inner[ScalarValue(pair.Key)] = NodeToValue(pair.Value);
                }
                return inner;
            case YamlSequenceNode seq:
                return seq.Children.Select(NodeToValue).ToList();
            case YamlScalarNode scalar:
                return ScalarToValue(scalar);
            default:
                return null;
        }
    }

    /// <summary>
    /// Decode a YAML scalar to a CLR value. Per the YamlDotNet caveat, numeric and
    /// boolean scalars are deliberately surfaced as <see cref="string"/> (the engine's
    /// §6 value pipeline classifies numerics via <c>decimal.TryParse</c>); only an
    /// explicit YAML null surfaces as CLR <c>null</c>.
    /// </summary>
    private static object? ScalarToValue(YamlScalarNode scalar)
    {
        // A plain-style scalar with a null value/tag is a YAML null (~, null, empty).
        var tag = scalar.Tag.IsEmpty ? "" : scalar.Tag.Value;
        if (tag == "tag:yaml.org,2002:null")
        {
            return null;
        }
        if (scalar.Style == YamlDotNet.Core.ScalarStyle.Plain)
        {
            var v = scalar.Value;
            if (v is null || v.Length == 0 || v == "~" ||
                v == "null" || v == "Null" || v == "NULL")
            {
                return null;
            }
        }
        return scalar.Value;
    }

    private static string ScalarValue(YamlNode node) =>
        node is YamlScalarNode scalar ? scalar.Value ?? "" : node.ToString() ?? "";
}
