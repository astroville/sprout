namespace Sprout;

/// <summary>
/// Configuration for a <see cref="SproutEngine"/> run. The base path defaults to
/// <c>db/seed/</c>; the dialect defaults to <see cref="SqliteDialect"/>.
/// </summary>
public sealed class SproutOptions
{
    /// <summary>
    /// The directory (or <see cref="SourceDirectory"/>) holding <c>seeds.list</c> and
    /// the seed files. Defaults to <c>db/seed</c>.
    /// </summary>
    public string BasePath { get; set; } = "db/seed";

    /// <summary>
    /// When set, seeds are read verbatim from this directory and <see cref="BasePath"/>
    /// is ignored. The conformance harness points this at each case directory.
    /// </summary>
    public string? SourceDirectory { get; set; }

    /// <summary>The dialect seam implementation. Defaults to SQLite.</summary>
    public IDialect Dialect { get; set; } = new SqliteDialect();

    /// <summary>Whether to write <c>sprout_history</c> rows (format.md §10/§11). Default true.</summary>
    public bool RecordHistory { get; set; } = true;

    /// <summary>
    /// Bypass the §12 checksum file-skip and re-run every file's entries (mirrors
    /// Java <c>forceApply</c>). Used to test entry-level idempotency directly.
    /// </summary>
    public bool ForceApply { get; set; }
}
