using System.Collections.Generic;
using System.IO;
using YamlDotNet.Serialization;

namespace Sprout.Conformance;

/// <summary>
/// Parses an <c>expected.yaml</c> manifest with the same YamlDotNet the engine uses
/// (RUNNER.md §5). Scalars surface as strings (so a manifest decimal written as the
/// quoted string <c>"1300.00"</c> is preserved verbatim for value-based comparison);
/// the runner never relies on YAML numeric coercion.
/// </summary>
internal static class ExpectedManifest
{
    public static Dictionary<string, object?> Read(string caseDir)
    {
        var path = Path.Combine(caseDir, "expected.yaml");
        var text = File.ReadAllText(path);
        var deserializer = new DeserializerBuilder().Build();
        var raw = deserializer.Deserialize<object?>(text);
        return Normalize(raw) as Dictionary<string, object?> ?? new Dictionary<string, object?>();
    }

    /// <summary>
    /// Recursively normalize YamlDotNet's <c>Dictionary&lt;object,object&gt;</c> /
    /// <c>List&lt;object&gt;</c> graph into string-keyed dictionaries and object lists,
    /// preserving an explicit YAML <c>null</c> as CLR null.
    /// </summary>
    public static object? Normalize(object? value)
    {
        switch (value)
        {
            case null:
                return null;
            case IDictionary<object, object> map:
            {
                var result = new Dictionary<string, object?>();
                foreach (var pair in map)
                {
                    result[pair.Key?.ToString() ?? ""] = Normalize(pair.Value);
                }
                return result;
            }
            case IList<object> list:
            {
                var result = new List<object?>();
                foreach (var item in list)
                {
                    result.Add(Normalize(item));
                }
                return result;
            }
            case string s:
                // YamlDotNet hands an explicit null scalar back as the string "null"
                // only for unquoted tokens it could not type; the default deserializer
                // already yields CLR null for `null`/`~`, so a string here is a real
                // string. Leave it verbatim.
                return s;
            default:
                return value;
        }
    }

    public static Dictionary<string, object?>? AsMap(object? value) =>
        value as Dictionary<string, object?>;

    public static List<Dictionary<string, object?>> AsListOfMaps(object? value)
    {
        var output = new List<Dictionary<string, object?>>();
        if (value is List<object?> list)
        {
            foreach (var item in list)
            {
                if (item is Dictionary<string, object?> map)
                {
                    output.Add(map);
                }
            }
        }
        return output;
    }
}
