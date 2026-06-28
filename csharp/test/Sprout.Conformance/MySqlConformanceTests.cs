using System;
using System.Collections.Generic;
using System.IO;
using System.Threading.Tasks;
using MySqlConnector;
using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// The live MySQL conformance harness — runs the SAME 18 cases under
/// <c>../conformance/cases/</c> against a REAL local MySQL, reusing the shared
/// <see cref="ConformanceRunner"/> and <see cref="Comparator"/> so the diff is
/// identical to the SQLite / Postgres harnesses.
/// </summary>
/// <remarks>
/// <para>
/// Per case: get a clean schema in the test DB (disable FK checks, DROP the user
/// tables + <c>sprout_checksum</c> + <c>sprout_history</c>, re-enable FK checks, then
/// load <c>schema.mysql.sql</c>), apply via the engine with <see cref="MySqlDialect"/>
/// over an open MySqlConnector connection, diff the four surfaces against the SAME
/// <c>expected.yaml</c>, then assert second-apply idempotency.
/// </para>
/// <para>
/// <b>Reachability.</b> Guarded by <see cref="Reachability"/>: if the server is
/// unreachable the theory skips per-case with a clear reason. In this environment the
/// server IS up, so all 18 run and MUST pass.
/// </para>
/// <para>
/// <b>Type-return handling.</b> MySqlConnector returns <c>DECIMAL(10,2)</c> as
/// <see cref="decimal"/> and a <c>BIGINT AUTO_INCREMENT</c> id as <see cref="long"/>.
/// The shared comparator (<see cref="Comparator.TryToDecimal"/>) already normalizes
/// both, so §6 value-equality (case 13) and the <c>$auto</c> id presence path hold.
/// The driver probe below pins those concrete scan types so a future connector change
/// fails loudly.
/// </para>
/// </remarks>
public sealed class MySqlConformanceTests
{
    private const string DefaultConnStr =
        "Server=127.0.0.1;Port=3306;Database=sprout_conformance_csharp;User ID=root;Password=;AllowPublicKeyRetrieval=true;SslMode=None";

    private static string ConnString =>
        Environment.GetEnvironmentVariable("SPROUT_MYSQL_CONNSTR") is { Length: > 0 } s ? s : DefaultConnStr;

    private static readonly string SchemaSql = File.ReadAllText(CorpusSupport.SchemaPath("schema.mysql.sql"));

    // User tables (FK children first) + the two engine-created metadata tables. The
    // reserved-word table is backtick-quoted; FK checks are disabled during the drop so
    // child/parent order never blocks.
    private static readonly string[] TargetTables =
    {
        "sprout_history", "sprout_checksum",
        "`order`", "membership", "account", "product", "category",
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
        Skip.IfNot(Reachability.Value.Ok, "MySQL not reachable: " + Reachability.Value.Reason);

        var caseDir = Path.Combine(CorpusSupport.CasesRoot, caseName);

        using var connection = new MySqlConnection(ConnString);
        connection.Open();

        ResetSchema(connection);

        // Real MySQL DECIMAL columns parse an exact decimal.
        var runner = new ConformanceRunner(new MySqlDialect(), preloadDecimalAsDouble: false);
        await runner.RunCaseAsync(connection, caseDir);
    }

    [SkippableFact]
    public void DriverProbe()
    {
        Skip.IfNot(Reachability.Value.Ok, "MySQL not reachable: " + Reachability.Value.Reason);

        using var connection = new MySqlConnection(ConnString);
        connection.Open();

        var num = ScalarObject(connection, "SELECT CAST('1300.00' AS DECIMAL(10,2))");
        Assert.True(num is decimal, $"MySqlConnector DECIMAL(10,2) scanned as {num?.GetType()}, want decimal");
        foreach (var form in new[] { "1300.00", "1300", "1.3e3" })
        {
            Assert.True(Comparator.ValueMatches(form, num, "price", new List<Dictionary<string, object?>>()),
                $"valueMatches({form}, mysqlDecimal) = false; §6 numeric equality broken (scan type {num?.GetType()})");
        }

        CorpusSupport.Exec(connection, "DROP TABLE IF EXISTS sprout_probe");
        CorpusSupport.Exec(connection, "CREATE TABLE sprout_probe (id BIGINT AUTO_INCREMENT PRIMARY KEY, v VARCHAR(8))");
        try
        {
            CorpusSupport.Exec(connection, "INSERT INTO sprout_probe (v) VALUES ('x')");
            var id = ScalarObject(connection, "SELECT id FROM sprout_probe");
            Assert.True(id is long, $"MySQL AUTO_INCREMENT id scanned as {id?.GetType()}, want long (the $auto/id presence path expects a scannable scalar)");
        }
        finally
        {
            CorpusSupport.Exec(connection, "DROP TABLE IF EXISTS sprout_probe");
        }
    }

    private static void ResetSchema(MySqlConnection connection)
    {
        CorpusSupport.Exec(connection, "SET FOREIGN_KEY_CHECKS=0");
        foreach (var tbl in TargetTables)
        {
            CorpusSupport.Exec(connection, "DROP TABLE IF EXISTS " + tbl);
        }
        CorpusSupport.Exec(connection, "SET FOREIGN_KEY_CHECKS=1");
        CorpusSupport.ExecSchema(connection, SchemaSql);
    }

    private static object? ScalarObject(MySqlConnection connection, string sql)
    {
        using var command = connection.CreateCommand();
        command.CommandText = sql;
        return command.ExecuteScalar();
    }

    private static (bool, string) ProbeServer()
    {
        try
        {
            using var connection = new MySqlConnection(ConnString);
            connection.Open();
            using var command = connection.CreateCommand();
            command.CommandText = "SELECT 1";
            command.ExecuteScalar();
            return (true, "");
        }
        catch (Exception ex)
        {
            return (false, ex.Message + " (set SPROUT_MYSQL_CONNSTR to a reachable server)");
        }
    }
}
