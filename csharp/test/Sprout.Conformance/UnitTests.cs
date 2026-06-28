using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// Focused unit tests for the two load-bearing .NET chokepoints: the
/// <see cref="ValueEquality"/> System.Decimal + YamlDotNet-string pipeline (format.md
/// §6) and the <see cref="RecordKey"/> canonical-JSON serializer (format.md §11). The
/// conformance corpus exercises these end-to-end; these pin the rules in isolation.
/// </summary>
public sealed class ValueEqualityTests
{
    [Theory]
    // YamlDotNet hands "1300.00" back as a string; it must compare equal by value to a
    // numeric DB column — the central .NET hazard.
    [InlineData("1300.00", 1300L, true)]
    [InlineData("1300", 1300.00, true)]
    [InlineData("1.3e3", 1300L, true)]
    [InlineData(1300, 1300.00, true)]
    [InlineData("1300", "1300.00", true)] // both numeric strings -> by value
    public void NumericValuesCompareByValue(object oldVal, object newVal, bool expectedEqual) =>
        Assert.Equal(expectedEqual, ValueEquality.ValuesEqual(oldVal, newVal));

    [Fact]
    public void BothNullAreEqual() =>
        Assert.True(ValueEquality.ValuesEqual(null, null));

    [Fact]
    public void DbNullCoalescesToNull() =>
        Assert.True(ValueEquality.ValuesEqual(System.DBNull.Value, null));

    [Fact]
    public void OneNullIsAChange() =>
        Assert.False(ValueEquality.ValuesEqual(null, "x"));

    [Fact]
    public void NumericVsNonNumericStringNeverEqual() =>
        Assert.False(ValueEquality.ValuesEqual(1300L, "alice"));

    [Fact]
    public void StringQuotedNumberVsNumericColumnIsAChangeOnlyIfDifferentValue() =>
        // "1300" is numeric-looking, so it compares by value to 1300 -> equal.
        Assert.True(ValueEquality.ValuesEqual(1300L, "1300"));

    [Fact]
    public void StringsCompareOrdinal()
    {
        Assert.True(ValueEquality.ValuesEqual("alice", "alice"));
        Assert.False(ValueEquality.ValuesEqual("alice", "Alice"));
    }
}

public sealed class RecordKeyTests
{
    [Fact]
    public void SingleKeyIsCanonicalJson()
    {
        var identity = new OrderedMap();
        identity.Put("code", "electronics");
        Assert.Equal("{\"code\":\"electronics\"}", RecordKey.Serialize(identity));
    }

    [Fact]
    public void CompositeKeyIsDeclarationOrderNotSorted()
    {
        var identity = new OrderedMap();
        identity.Put("tenant_id", "acme");
        identity.Put("code", "x");
        Assert.Equal("{\"tenant_id\":\"acme\",\"code\":\"x\"}", RecordKey.Serialize(identity));
    }

    [Fact]
    public void NoInsignificantWhitespace()
    {
        var identity = new OrderedMap();
        identity.Put("email", "a@x.com");
        var json = RecordKey.Serialize(identity);
        Assert.DoesNotContain(" ", json);
    }
}
