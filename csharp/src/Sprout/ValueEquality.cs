using System;
using System.Globalization;

namespace Sprout;

/// <summary>
/// Value-based equality for change detection (format.md §6). The comparison is
/// value-based, not representation-based, and holds regardless of how YamlDotNet
/// typed the scalar (it commonly hands numerics back as <see cref="string"/>) or how
/// the ADO.NET provider typed the column.
/// </summary>
internal static class ValueEquality
{
    /// <summary>
    /// Coalesce <see cref="DBNull"/> (what ADO.NET returns for SQL NULL) to CLR
    /// <c>null</c>. This MUST run before comparison or both-null detection breaks
    /// (csharp-lib-spec — a .NET-specific MUST with no Java analogue).
    /// </summary>
    public static object? Coalesce(object? value) =>
        value is null || value is DBNull ? null : value;

    /// <summary>
    /// Normalize a numeric-bearing value into a canonical <see cref="decimal"/> that
    /// compares by value, not scale. The <paramref name="isNumeric"/> result reports
    /// whether the value is numeric at all.
    /// </summary>
    /// <remarks>
    /// The numeric-looking <see cref="string"/> branch is load-bearing: YamlDotNet
    /// hands <c>price: 1300.00</c> back as the string <c>"1300.00"</c>, which MUST be
    /// parsed straight to <see cref="decimal"/> via <c>decimal.TryParse</c> with
    /// <see cref="CultureInfo.InvariantCulture"/> <em>before</em> any
    /// <see cref="double"/> fallback, so it never picks up binary-float artifacts and
    /// never compares unequal to a numeric DB column.
    /// </remarks>
    public static bool TryToDecimal(object? value, out decimal result)
    {
        result = default;
        switch (value)
        {
            case null:
            case DBNull:
                return false;
            case decimal d:
                result = d;
                return true;
            case sbyte n: result = n; return true;
            case byte n: result = n; return true;
            case short n: result = n; return true;
            case ushort n: result = n; return true;
            case int n: result = n; return true;
            case uint n: result = n; return true;
            case long n: result = n; return true;
            case ulong n: result = n; return true;
            case float f:
                // Round-trip through the shortest exact string so 1300.00 does not
                // pick up binary-float artifacts.
                return decimal.TryParse(
                    f.ToString("R", CultureInfo.InvariantCulture),
                    NumberStyles.Number | NumberStyles.AllowExponent,
                    CultureInfo.InvariantCulture, out result);
            case double dbl:
                return decimal.TryParse(
                    dbl.ToString("R", CultureInfo.InvariantCulture),
                    NumberStyles.Number | NumberStyles.AllowExponent,
                    CultureInfo.InvariantCulture, out result);
            case string s:
                // Parse a numeric-looking string straight to decimal BEFORE any double
                // fallback (the central .NET YAML hazard). InvariantCulture so a
                // comma-decimal locale never changes parsing.
                return decimal.TryParse(
                    s,
                    NumberStyles.Number | NumberStyles.AllowExponent,
                    CultureInfo.InvariantCulture, out result);
            default:
                return false;
        }
    }

    /// <summary>
    /// Realizes format.md §6 value-based equality for change detection:
    /// <list type="number">
    /// <item>both null → equal</item>
    /// <item>exactly one null → change</item>
    /// <item>both numeric → compare by value (scale-insensitive)</item>
    /// <item>exactly one numeric → never equal (no numeric/string coercion)</item>
    /// <item>both strings → exact (ordinal) string equality</item>
    /// <item>other scalars → equality by value</item>
    /// </list>
    /// </summary>
    public static bool ValuesEqual(object? oldValue, object? newValue)
    {
        var oldVal = Coalesce(oldValue);
        var newVal = Coalesce(newValue);

        var oldNull = oldVal is null;
        var newNull = newVal is null;
        if (oldNull && newNull)
        {
            return true;
        }
        if (oldNull != newNull)
        {
            return false;
        }

        var oldNumeric = TryToDecimal(oldVal, out var od);
        var newNumeric = TryToDecimal(newVal, out var nd);
        if (oldNumeric && newNumeric)
        {
            return decimal.Compare(od, nd) == 0;
        }
        if (oldNumeric != newNumeric)
        {
            // Exactly one side is numeric → never equal (§6 rule 4).
            return false;
        }

        // Neither side is numeric.
        if (oldVal is string os && newVal is string ns)
        {
            return string.Equals(os, ns, StringComparison.Ordinal);
        }

        if (oldVal is bool ob && newVal is bool nb)
        {
            return ob == nb;
        }

        return Equals(oldVal, newVal);
    }
}
