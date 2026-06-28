using System.Collections.Generic;
using System.Globalization;

namespace Sprout;

/// <summary>
/// The SQLite reference dialect (dialect-seam §6). Emitted SQL matches the
/// normative spec byte-for-byte: ANSI double-quote identifiers, the two metadata
/// CREATE statements, and named bind tokens.
/// </summary>
/// <remarks>
/// <para>
/// dialect-seam §6.3 specifies <c>placeholder(index)</c> returns <c>"?"</c> and
/// <c>paramStyle()</c> is <c>POSITIONAL_ANONYMOUS</c> for a JDBC-backed build.
/// The .NET port realizes the seam's documented named-parameter refinement
/// (csharp-lib-spec "Parameter handling"): Microsoft.Data.Sqlite binds named
/// parameters most reliably, so <c>Placeholder</c> returns <c>$p{index}</c> and
/// <c>ParamStyle</c> is <see cref="ParamStyle.Named"/>. This is additive within
/// the seam's existing signature and changes nothing in the conformance corpus
/// (SQLite stores the same rows regardless of bind-token spelling).
/// </para>
/// </remarks>
public sealed class SqliteDialect : IDialect
{
    private static readonly IReadOnlyList<string> Ddl = new[]
    {
        "CREATE TABLE IF NOT EXISTS sprout_checksum (\n" +
        "    file_name TEXT PRIMARY KEY,\n" +
        "    checksum TEXT NOT NULL,\n" +
        "    applied_at TEXT DEFAULT CURRENT_TIMESTAMP\n" +
        ")",

        "CREATE TABLE IF NOT EXISTS sprout_history (\n" +
        "    id INTEGER PRIMARY KEY AUTOINCREMENT,\n" +
        "    file_name TEXT NOT NULL,\n" +
        "    table_name TEXT NOT NULL,\n" +
        "    record_key TEXT NOT NULL,\n" +
        "    action TEXT NOT NULL,\n" +
        "    applied_at TEXT DEFAULT CURRENT_TIMESTAMP\n" +
        ")",
    };

    public IReadOnlyList<string> MetadataDdl() => Ddl;

    public string Quote(string identifier) =>
        "\"" + identifier.Replace("\"", "\"\"") + "\"";

    public string Placeholder(int index) =>
        "$p" + index.ToString(CultureInfo.InvariantCulture);

    public string ParameterName(int index) =>
        "$p" + index.ToString(CultureInfo.InvariantCulture);

    public ParamStyle ParamStyle() => Sprout.ParamStyle.Named;

    public string Name() => "sqlite";
}
