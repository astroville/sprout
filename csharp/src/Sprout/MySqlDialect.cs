using System.Collections.Generic;
using System.Globalization;

namespace Sprout;

/// <summary>
/// The MySQL dialect (dialect-seam §7.2). An additive realization of the same
/// <see cref="IDialect"/> seam <see cref="SqliteDialect"/> satisfies — no interface
/// change.
/// </summary>
/// <remarks>
/// <para>
/// <b>Quoting.</b> Backtick (<c>`</c>) with backtick-doubling escape — the ONLY
/// target dialect needing a non-<c>"</c> quote character, exactly the divergence
/// the seam isolates via <see cref="Quote"/> (dialect-seam §7.2).
/// </para>
/// <para>
/// <b>Placeholders.</b> dialect-seam §7.2 sketches <c>POSITIONAL_ANONYMOUS</c>
/// (<c>?</c>) for a positional MySQL build. The .NET port realizes the seam's
/// documented named-parameter refinement (csharp-lib-spec "Parameter handling"):
/// MySqlConnector binds named <c>@pN</c> parameters reliably and the engine binds
/// named parameters everywhere (mirroring <see cref="SqliteDialect"/>), so
/// <c>Placeholder</c> returns <c>@pN</c> and <c>ParamStyle</c> is
/// <see cref="ParamStyle.Named"/>. This is additive within the seam's existing
/// signature and changes nothing in the conformance corpus (MySQL stores the same
/// rows regardless of bind-token spelling).
/// </para>
/// <para>
/// <b>Metadata DDL.</b> The same two logical tables as the reference dialect,
/// spelled with <c>BIGINT AUTO_INCREMENT</c> for <c>sprout_history.id</c>,
/// <c>VARCHAR(1024)</c> for <c>record_key</c> (plain text, NOT a JSON column), and
/// <c>DATETIME</c> for the history <c>applied_at</c> to avoid the bare-TIMESTAMP
/// implicit <c>ON UPDATE</c> trap (dialect-seam §7.2).
/// </para>
/// </remarks>
public sealed class MySqlDialect : IDialect
{
    private static readonly IReadOnlyList<string> Ddl = new[]
    {
        "CREATE TABLE IF NOT EXISTS sprout_checksum (\n" +
        "    file_name VARCHAR(255) PRIMARY KEY,\n" +
        "    checksum VARCHAR(32) NOT NULL,\n" +
        "    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP\n" +
        ")",

        "CREATE TABLE IF NOT EXISTS sprout_history (\n" +
        "    id BIGINT AUTO_INCREMENT PRIMARY KEY,\n" +
        "    file_name VARCHAR(255) NOT NULL,\n" +
        "    table_name VARCHAR(255) NOT NULL,\n" +
        "    record_key VARCHAR(1024) NOT NULL,\n" +
        "    action VARCHAR(32) NOT NULL,\n" +
        "    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP\n" +
        ")",
    };

    public IReadOnlyList<string> MetadataDdl() => Ddl;

    public string Quote(string identifier) =>
        "`" + identifier.Replace("`", "``") + "`";

    public string Placeholder(int index) =>
        "@p" + index.ToString(CultureInfo.InvariantCulture);

    // ParameterName mirrors the placeholder's @-sigil spelling. MySqlConnector
    // accepts DbParameter.ParameterName with or without the leading "@" and matches
    // it against the @pN token in the SQL.
    public string ParameterName(int index) =>
        "@p" + index.ToString(CultureInfo.InvariantCulture);

    public ParamStyle ParamStyle() => Sprout.ParamStyle.Named;

    public string Name() => "mysql";
}
