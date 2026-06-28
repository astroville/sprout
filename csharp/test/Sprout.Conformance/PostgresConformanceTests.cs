using System;
using System.Collections.Generic;
using System.IO;
using System.Threading.Tasks;
using Npgsql;
using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// The live Postgres conformance harness — runs the SAME 18 cases under
/// <c>../conformance/cases/</c> against a REAL local Postgres, reusing the shared
/// <see cref="ConformanceRunner"/> and <see cref="Comparator"/> so the diff is
/// identical to the SQLite harness.
/// </summary>
/// <remarks>
/// <para>
/// Per case: get a clean schema in the test DB (DROP the user tables +
/// <c>sprout_checksum</c> + <c>sprout_history</c> with CASCADE, then load
/// <c>schema.postgres.sql</c>), apply via the engine with <see cref="PostgresDialect"/>
/// over an open Npgsql connection, diff the four surfaces against the SAME
/// <c>expected.yaml</c>, then assert second-apply idempotency.
/// </para>
/// <para>
/// <b>Reachability.</b> Guarded by <see cref="ServerReachable"/>: if the server is
/// unreachable the theory is skipped per-case via <c>Skip.If</c> (xunit) with a clear
/// reason. In this environment the server IS up, so all 18 run and MUST pass.
/// </para>
/// <para>
/// <b>Type-return handling.</b> Npgsql returns <c>numeric</c> as <see cref="decimal"/>
/// and a <c>BIGINT GENERATED ALWAYS AS IDENTITY</c> id as <see cref="long"/>. The
/// shared comparator (<see cref="Comparator.TryToDecimal"/>) already normalizes both,
/// so §6 value-equality (case 13) and the <c>$auto</c> id presence path hold. The
/// driver probe below pins those concrete scan types so a future Npgsql change fails
/// loudly.
/// </para>
/// </remarks>
public sealed class PostgresConformanceTests
{
    private const string DefaultConnStr =
        "Host=localhost;Port=5432;Database=sprout_conformance_csharp;Username=bwheeler";

    private static string ConnString =>
        Environment.GetEnvironmentVariable("SPROUT_PG_CONNSTR") is { Length: > 0 } s ? s : DefaultConnStr;

    private static readonly string SchemaSql = File.ReadAllText(CorpusSupport.SchemaPath("schema.postgres.sql"));

    // User tables (FK children first) + the two engine-created metadata tables. All are
    // dropped before each case for a clean per-case slate (Postgres has no :memory:
    // fresh-DB trick).
    private static readonly string[] TargetTables =
    {
        "sprout_history", "sprout_checksum",
        "\"order\"", "membership", "account", "product", "category",
    };

    private static readonly Lazy<(bool Ok, string Reason)> Reachability = new(ProbeServer);

    public static IEnumerable<object[]> Cases()
    {
        foreach (var name in CorpusSupport.CaseNames())
        {
            yield return new object[] { name };
        }
    }

    [SkippableTheory]
    [MemberData(nameof(Cases))]
    public async Task ConformanceCase(string caseName)
    {
        Skip.IfNot(Reachability.Value.Ok, "Postgres not reachable: " + Reachability.Value.Reason);

        var caseDir = Path.Combine(CorpusSupport.CasesRoot, caseName);

        using var connection = new NpgsqlConnection(ConnString);
        connection.Open();

        ResetSchema(connection);

        // Real Postgres DECIMAL columns parse an exact decimal (no NUMERIC affinity).
        var runner = new ConformanceRunner(new PostgresDialect(), preloadDecimalAsDouble: false);
        await runner.RunCaseAsync(connection, caseDir);
    }

    [SkippableFact]
    public void DriverProbe()
    {
        Skip.IfNot(Reachability.Value.Ok, "Postgres not reachable: " + Reachability.Value.Reason);

        using var connection = new NpgsqlConnection(ConnString);
        connection.Open();

        var num = ScalarObject(connection, "SELECT CAST('1300.00' AS DECIMAL(10,2))");
        Assert.True(num is decimal, $"Npgsql NUMERIC(10,2) scanned as {num?.GetType()}, want decimal");
        foreach (var form in new[] { "1300.00", "1300", "1.3e3" })
        {
            Assert.True(Comparator.ValueMatches(form, num, "price", new List<Dictionary<string, object?>>()),
                $"valueMatches({form}, pgNumeric) = false; §6 numeric equality broken (scan type {num?.GetType()})");
        }

        var id = ScalarObject(connection, "SELECT CAST(42 AS BIGINT)");
        Assert.True(id is long, $"Npgsql BIGINT scanned as {id?.GetType()}, want long (the $auto/id presence path expects a scannable scalar)");
    }

    private static void ResetSchema(NpgsqlConnection connection)
    {
        foreach (var tbl in TargetTables)
        {
            CorpusSupport.Exec(connection, "DROP TABLE IF EXISTS " + tbl + " CASCADE");
        }
        CorpusSupport.ExecSchema(connection, SchemaSql);
    }

    private static object? ScalarObject(NpgsqlConnection connection, string sql)
    {
        using var command = connection.CreateCommand();
        command.CommandText = sql;
        return command.ExecuteScalar();
    }

    private static (bool, string) ProbeServer()
    {
        try
        {
            using var connection = new NpgsqlConnection(ConnString);
            connection.Open();
            using var command = connection.CreateCommand();
            command.CommandText = "SELECT 1";
            command.ExecuteScalar();
            return (true, "");
        }
        catch (Exception ex)
        {
            return (false, ex.Message + " (set SPROUT_PG_CONNSTR to a reachable server)");
        }
    }
}
