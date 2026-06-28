using System;
using System.Buffers;
using System.Globalization;
using System.Text;
using System.Text.Encodings.Web;
using System.Text.Json;

namespace Sprout;

/// <summary>
/// Serializes an identity into canonical JSON per format.md §11.2: a JSON object,
/// no insignificant whitespace, keys in declaration order (NOT sorted), string
/// values double-quoted with JSON escaping, numbers in their JSON numeric form.
/// </summary>
internal static class RecordKey
{
    private static readonly JsonWriterOptions WriterOptions = new()
    {
        Indented = false,
        // Pin minimal escaping so '<', '>', '&', '+', and non-ASCII are NOT emitted
        // as \uXXXX, keeping record_key byte-identical to the other engines' canonical
        // JSON (csharp-lib-spec — the cross-engine escaping hazard).
        Encoder = JavaScriptEncoder.UnsafeRelaxedJsonEscaping,
    };

    /// <summary>
    /// Serialize <paramref name="identity"/> (carried in declaration order) to the
    /// canonical-JSON record_key string. The object is assembled by hand in
    /// declaration order so key order is controlled explicitly — never left to
    /// dictionary iteration order.
    /// </summary>
    public static string Serialize(OrderedMap identity)
    {
        var buffer = new ArrayBufferWriter<byte>();
        using (var writer = new Utf8JsonWriter(buffer, WriterOptions))
        {
            writer.WriteStartObject();
            foreach (var key in identity.Keys)
            {
                var value = identity.Get(key);
                WriteProperty(writer, key, value);
            }
            writer.WriteEndObject();
        }
        return Encoding.UTF8.GetString(buffer.WrittenSpan);
    }

    private static void WriteProperty(Utf8JsonWriter writer, string name, object? value)
    {
        switch (value)
        {
            case null:
            case DBNull:
                writer.WriteNull(name);
                return;
            case bool b:
                writer.WriteBoolean(name, b);
                return;
            case string s:
                // Most identity values arrive as YamlDotNet strings. A numeric-looking
                // string is still an identity string here — record_key follows the
                // identity's literal value, and the corpus pins string-valued keys.
                writer.WriteString(name, s);
                return;
            case decimal dec:
                writer.WriteNumber(name, dec);
                return;
            case sbyte or byte or short or ushort or int or uint or long:
                writer.WriteNumber(name, Convert.ToInt64(value, CultureInfo.InvariantCulture));
                return;
            case ulong ul:
                writer.WriteNumber(name, ul);
                return;
            case float or double:
                writer.WriteNumber(name, Convert.ToDouble(value, CultureInfo.InvariantCulture));
                return;
            default:
                writer.WriteString(name, value.ToString());
                return;
        }
    }
}
