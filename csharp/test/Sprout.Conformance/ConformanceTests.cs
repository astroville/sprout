using System.Collections.Generic;
using System.IO;
using System.Threading.Tasks;
using Microsoft.Data.Sqlite;
using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// The SQLite conformance harness (RUNNER.md) against in-memory Microsoft.Data.Sqlite.
/// Each case under <c>../conformance/cases/</c> runs as one <c>[Theory]</c> case: open
/// a fresh in-memory SQLite connection (kept open for the case), exec <c>schema.sql</c>,
/// then delegate the preload / apply / four-surface diff / idempotency to the shared
/// <see cref="ConformanceRunner"/>.
/// </summary>
public sealed class ConformanceTests
{
    private static readonly string SchemaSql = File.ReadAllText(CorpusSupport.SchemaPath("schema.sql"));

    public static IEnumerable<object[]> Cases()
    {
        foreach (var name in CorpusSupport.CaseNames())
        {
            yield return new object[] { name };
        }
    }

    [Theory]
    [MemberData(nameof(Cases))]
    public async Task ConformanceCase(string caseName)
    {
        var caseDir = Path.Combine(CorpusSupport.CasesRoot, caseName);

        // In-memory SQLite is per-connection: keep ONE connection open for the whole
        // case so the engine sees the schema and preloaded rows (RUNNER.md §3.1).
        using var connection = new SqliteConnection("Data Source=:memory:");
        connection.Open();
        CorpusSupport.ExecSchema(connection, SchemaSql);

        // SQLite stores DECIMAL with NUMERIC affinity, so preload decimals bind as a
        // real number (double).
        var runner = new ConformanceRunner(new SqliteDialect(), preloadDecimalAsDouble: true);
        await runner.RunCaseAsync(connection, caseDir);
    }
}
