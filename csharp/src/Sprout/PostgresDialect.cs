using System.Collections.Generic;
using System.Globalization;

namespace Sprout;

/// <summary>
/// The PostgreSQL dialect (dialect-seam §7.1). An additive realization of the same
/// <see cref="IDialect"/> seam <see cref="SqliteDialect"/> satisfies — no interface
/// change.
/// </summary>
/// <remarks>
/// <para>
/// <b>Quoting.</b> ANSI double-quote with <c>""</c> doubling — identical rule to
/// SQLite, so the quoting behavior is effectively shared (dialect-seam §6.2, §7.1).
/// </para>
/// <para>
/// <b>Placeholders.</b> dialect-seam §7.1 sketches <c>POSITIONAL_NUMBERED</c>
/// (<c>$N</c>) for a native-protocol Postgres build. The .NET port realizes the
/// seam's documented named-parameter refinement (csharp-lib-spec "Parameter
/// handling"): Npgsql binds named <c>@pN</c> parameters reliably and the engine
/// binds named parameters everywhere (mirroring <see cref="SqliteDialect"/>), so
/// <c>Placeholder</c> returns <c>@pN</c> and <c>ParamStyle</c> is
/// <see cref="ParamStyle.Named"/>. This is additive within the seam's existing
/// signature and changes nothing in the conformance corpus (Postgres stores the
/// same rows regardless of bind-token spelling).
/// </para>
/// <para>
/// <b>Metadata DDL.</b> The same two logical tables as the reference dialect,
/// spelled with <c>BIGINT GENERATED ALWAYS AS IDENTITY</c> for
/// <c>sprout_history.id</c>, <c>TIMESTAMPTZ DEFAULT now()</c> for
/// <c>applied_at</c>, and <c>VARCHAR(1024)</c> for <c>record_key</c>
/// (dialect-seam §7.1).
/// </para>
/// </remarks>
public sealed class PostgresDialect : IDialect
{
    private static readonly IReadOnlyList<string> Ddl = new[]
    {
        "CREATE TABLE IF NOT EXISTS sprout_checksum (\n" +
        "    file_name VARCHAR(255) PRIMARY KEY,\n" +
        "    checksum VARCHAR(32) NOT NULL,\n" +
        "    applied_at TIMESTAMPTZ DEFAULT now()\n" +
        ")",

        "CREATE TABLE IF NOT EXISTS sprout_history (\n" +
        "    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,\n" +
        "    file_name VARCHAR(255) NOT NULL,\n" +
        "    table_name VARCHAR(255) NOT NULL,\n" +
        "    record_key VARCHAR(1024) NOT NULL,\n" +
        "    action VARCHAR(32) NOT NULL,\n" +
        "    applied_at TIMESTAMPTZ DEFAULT now()\n" +
        ")",
    };

    public IReadOnlyList<string> MetadataDdl() => Ddl;

    public string Quote(string identifier) =>
        "\"" + identifier.Replace("\"", "\"\"") + "\"";

    public string Placeholder(int index) =>
        "@p" + index.ToString(CultureInfo.InvariantCulture);

    // ParameterName carries the same @-sigil spelling as the placeholder. Npgsql
    // accepts DbParameter.ParameterName with or without the leading "@" and matches
    // it against the @pN token in the SQL; mirroring Placeholder keeps the two
    // sides trivially aligned (as SqliteDialect does with its "$pN" form).
    public string ParameterName(int index) =>
        "@p" + index.ToString(CultureInfo.InvariantCulture);

    public ParamStyle ParamStyle() => Sprout.ParamStyle.Named;

    public string Name() => "postgres";
}
