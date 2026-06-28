using System.Collections.Generic;
using System.Linq;

namespace Sprout;

/// <summary>The result of executing one entry (format.md §5.1).</summary>
public enum Outcome
{
    Inserted,
    Updated,
    Deleted,
    Skipped,
    Failed,
}

public static class OutcomeExtensions
{
    /// <summary>The uppercase outcome name the conformance harness asserts.</summary>
    public static string ToUpperName(this Outcome o) => o switch
    {
        Outcome.Inserted => "INSERTED",
        Outcome.Updated => "UPDATED",
        Outcome.Deleted => "DELETED",
        Outcome.Skipped => "SKIPPED",
        Outcome.Failed => "FAILED",
        _ => "UNKNOWN",
    };

    /// <summary>The lowercased outcome name written to <c>sprout_history.action</c> (format.md §11).</summary>
    public static string ToActionName(this Outcome o) => o switch
    {
        Outcome.Inserted => "inserted",
        Outcome.Updated => "updated",
        Outcome.Deleted => "deleted",
        Outcome.Skipped => "skipped",
        Outcome.Failed => "failed",
        _ => "unknown",
    };
}

/// <summary>One entry's outcome.</summary>
public sealed class EntryResult
{
    public EntryResult(
        string table,
        Outcome outcome,
        IReadOnlyDictionary<string, object?> key,
        IReadOnlyList<string> keyOrder)
    {
        Table = table;
        Outcome = outcome;
        Key = key;
        KeyOrder = keyOrder;
    }

    /// <summary>Target table name as declared.</summary>
    public string Table { get; }

    /// <summary>INSERTED | UPDATED | DELETED | SKIPPED | FAILED.</summary>
    public Outcome Outcome { get; }

    /// <summary>The identity map (case-folded keys).</summary>
    public IReadOnlyDictionary<string, object?> Key { get; }

    /// <summary>
    /// The identity column names in declaration order, preserved for record_key
    /// serialization (§11) since <see cref="Key"/> is unordered.
    /// </summary>
    public IReadOnlyList<string> KeyOrder { get; }
}

/// <summary>One seed file's apply report.</summary>
public sealed class FileResult
{
    public FileResult(string name, bool success, bool skipped, IReadOnlyList<EntryResult> entries)
    {
        Name = name;
        Success = success;
        Skipped = skipped;
        Entries = entries;
    }

    /// <summary>Seed file name, extension stripped (§13).</summary>
    public string Name { get; }

    /// <summary>False if a FAILED entry rolled the file back (§10).</summary>
    public bool Success { get; }

    /// <summary>True if the whole file was checksum-skipped (§12); <see cref="Entries"/> is empty.</summary>
    public bool Skipped { get; }

    /// <summary>Per-entry results in document order; empty when <see cref="Skipped"/>.</summary>
    public IReadOnlyList<EntryResult> Entries { get; }
}

/// <summary>The per-file apply report, in apply order.</summary>
public sealed class SproutResult
{
    public SproutResult(IReadOnlyList<FileResult> files)
    {
        Files = files;
    }

    public IReadOnlyList<FileResult> Files { get; }

    /// <summary>True iff every file succeeded (no FAILED entry rolled a file back).</summary>
    public bool Success => Files.All(f => f.Success);
}
