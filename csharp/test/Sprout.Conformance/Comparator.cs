using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;

namespace Sprout.Conformance;

/// <summary>
/// The shared manifest comparator (RUNNER.md §4), implemented once and reused across
/// cases so the .NET runner diffs identically to every other engine's runner:
/// numeric-value decimals, explicit null, and the <c>$auto</c>/<c>$present</c>/
/// <c>$absent</c> sentinels.
/// </summary>
internal static class Comparator
{
    public static bool IsSentinel(object? value) =>
        value is string s && (s == "$auto" || s == "$present" || s == "$absent");

    /// <summary>
    /// Try to normalize a value into a canonical <see cref="decimal"/> for value-based
    /// comparison (RUNNER.md §4.2 — same §6 numeric rule the engine uses).
    /// </summary>
    public static bool TryToDecimal(object? value, out decimal result)
    {
        result = default;
        switch (value)
        {
            case null:
            case DBNull:
                return false;
            case decimal d: result = d; return true;
            case sbyte n: result = n; return true;
            case byte n: result = n; return true;
            case short n: result = n; return true;
            case ushort n: result = n; return true;
            case int n: result = n; return true;
            case uint n: result = n; return true;
            case long n: result = n; return true;
            case ulong n: result = n; return true;
            case float f:
                return decimal.TryParse(f.ToString("R", CultureInfo.InvariantCulture),
                    NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out result);
            case double dbl:
                return decimal.TryParse(dbl.ToString("R", CultureInfo.InvariantCulture),
                    NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out result);
            case string s:
                if (IsSentinel(s))
                {
                    return false;
                }
                return decimal.TryParse(s.Trim(),
                    NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out result);
            default:
                return false;
        }
    }

    public static string AsString(object? value)
    {
        if (value is null || value is DBNull)
        {
            return "";
        }
        return value switch
        {
            byte[] bytes => System.Text.Encoding.UTF8.GetString(bytes),
            _ => Convert.ToString(value, CultureInfo.InvariantCulture) ?? "",
        };
    }

    /// <summary>
    /// Compare one asserted manifest value against a DB value (RUNNER.md §4.2/§4.3).
    /// Handles the <c>$auto</c> sentinel, literal null, decimals by numeric value, and
    /// otherwise exact string equality.
    /// </summary>
    public static bool ValueMatches(object? expected, object? actual, string column, IReadOnlyList<Dictionary<string, object?>> actualRows)
    {
        if (expected is string es && es == "$auto")
        {
            return Coalesce(actual) != null && AutoColumnDistinct(column, actualRows);
        }
        var exp = Coalesce(expected);
        var act = Coalesce(actual);
        if (exp is null)
        {
            return act is null;
        }
        if (act is null)
        {
            return false;
        }
        if (TryToDecimal(exp, out var ed) && TryToDecimal(act, out var ad))
        {
            return decimal.Compare(ed, ad) == 0;
        }
        return string.Equals(AsString(exp), AsString(act), StringComparison.Ordinal);
    }

    public static object? Coalesce(object? value) =>
        value is null || value is DBNull ? null : value;

    private static bool AutoColumnDistinct(string column, IReadOnlyList<Dictionary<string, object?>> rows)
    {
        var seen = new HashSet<string>();
        foreach (var row in rows)
        {
            var v = LookupCol(row, column);
            if (Coalesce(v) is null)
            {
                return false;
            }
            if (!seen.Add(AsString(v)))
            {
                return false;
            }
        }
        return true;
    }

    public static object? LookupCol(Dictionary<string, object?> row, string col)
    {
        if (row.TryGetValue(col, out var v))
        {
            return v;
        }
        foreach (var kv in row)
        {
            if (string.Equals(kv.Key, col, StringComparison.OrdinalIgnoreCase))
            {
                return kv.Value;
            }
        }
        return null;
    }

    /// <summary>The asserted columns whose expected values are concrete (not sentinels), used as sort keys.</summary>
    public static List<string> ConcreteCols(IReadOnlyList<Dictionary<string, object?>> rows)
    {
        var seen = new HashSet<string>();
        var cols = new List<string>();
        foreach (var row in rows)
        {
            foreach (var kv in row)
            {
                if (!IsSentinel(kv.Value) && seen.Add(kv.Key))
                {
                    cols.Add(kv.Key);
                }
            }
        }
        cols.Sort(StringComparer.Ordinal);
        return cols;
    }

    public static string SortString(object? value)
    {
        var v = Coalesce(value);
        if (v is null)
        {
            return " ";
        }
        if (IsSentinel(v))
        {
            return "￿";
        }
        if (TryToDecimal(v, out var d))
        {
            return d.ToString(CultureInfo.InvariantCulture);
        }
        return AsString(v);
    }

    public static List<Dictionary<string, object?>> SortRowsByCols(
        IReadOnlyList<Dictionary<string, object?>> rows, List<string> cols)
    {
        var output = rows.ToList();
        output.Sort((a, b) =>
        {
            foreach (var c in cols)
            {
                var si = SortString(LookupCol(a, c));
                var sj = SortString(LookupCol(b, c));
                var cmp = string.CompareOrdinal(si, sj);
                if (cmp != 0)
                {
                    return cmp;
                }
            }
            return 0;
        });
        return output;
    }

    public static bool IsLowerHex32(string s)
    {
        if (s.Length != 32)
        {
            return false;
        }
        foreach (var c in s)
        {
            if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')))
            {
                return false;
            }
        }
        return true;
    }
}
