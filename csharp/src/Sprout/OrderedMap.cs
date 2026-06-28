using System.Collections.Generic;

namespace Sprout;

/// <summary>
/// An insertion-ordered key/value structure. .NET <see cref="Dictionary{TKey,TValue}"/>
/// enumeration order is not contractually guaranteed, which is incorrect for every
/// place format.md requires document/declaration order: the WHERE/SET/INSERT column
/// lists (§9), the record_key canonical-JSON key order (§11), and the identity key
/// order (§4.1). Every order-sensitive structure carries an explicit ordered list of
/// keys, never a bare dictionary's iteration order.
/// </summary>
internal sealed class OrderedMap
{
    private readonly List<string> _keys = new();
    private readonly Dictionary<string, object?> _values = new();

    public IReadOnlyList<string> Keys => _keys;

    public int Count => _keys.Count;

    public bool IsEmpty => _keys.Count == 0;

    /// <summary>
    /// Appends <paramref name="key"/> in declaration order on first insertion and
    /// stores <paramref name="value"/>. A repeated key overwrites the value but keeps
    /// its original position.
    /// </summary>
    public void Put(string key, object? value)
    {
        if (!_values.ContainsKey(key))
        {
            _keys.Add(key);
        }
        _values[key] = value;
    }

    public bool TryGet(string key, out object? value) => _values.TryGetValue(key, out value);

    public object? Get(string key) => _values.TryGetValue(key, out var v) ? v : null;

    public bool Has(string key) => _values.ContainsKey(key);

    /// <summary>Copies the contents into a plain dictionary for the API edge.</summary>
    public Dictionary<string, object?> ToDictionary()
    {
        var output = new Dictionary<string, object?>(_keys.Count);
        foreach (var k in _keys)
        {
            output[k] = _values[k];
        }
        return output;
    }
}
