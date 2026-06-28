using System;
using System.Collections.Generic;
using System.Data;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using Microsoft.Data.Sqlite;
using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// The xUnit conformance harness implementing RUNNER.md against in-memory
/// Microsoft.Data.Sqlite. Each case under <c>../conformance/cases/</c> runs as one
/// <c>[Theory]</c> case: open a fresh in-memory SQLite connection (kept open for the
/// case), exec <c>schema.sql</c>, preload, apply via the engine's async surface, diff
/// the four surfaces against <c>expected.yaml</c>, then second-apply idempotency.
/// </summary>
public sealed class ConformanceTests
{
    private static readonly string CorpusRoot = LocateCorpus();
    private static readonly string CasesRoot = Path.Combine(CorpusRoot, "cases");
    private static readonly string SchemaSql = File.ReadAllText(Path.Combine(CorpusRoot, "schema.sql"));

    public static IEnumerable<object[]> Cases()
    {
        foreach (var dir in Directory.GetDirectories(CasesRoot).OrderBy(d => d, StringComparer.Ordinal))
        {
            yield return new object[] { Path.GetFileName(dir) };
        }
    }

    [Theory]
    [MemberData(nameof(Cases))]
    public async Task ConformanceCase(string caseName)
    {
        var caseDir = Path.Combine(CasesRoot, caseName);
        var expected = ExpectedManifest.Read(caseDir);

        // In-memory SQLite is per-connection: keep ONE connection open for the whole
        // case so the engine sees the schema and preloaded rows (RUNNER.md §3.1).
        using var connection = new SqliteConnection("Data Source=:memory:");
        connection.Open();

        ExecSchema(connection, SchemaSql);

        if (ExpectedManifest.AsMap(expected.GetValueOrDefault("preload")) is { } preload)
        {
            ApplyPreload(connection, preload);
        }

        var options = new SproutOptions
        {
            SourceDirectory = caseDir,
            Dialect = new SqliteDialect(),
        };
        var engine = new SproutEngine(options);

        // 3.3 First apply — exercise the ASYNC primary surface.
        var first = await engine.ApplyAsync(connection);

        // 3.4 Four-surface diff.
        AssertOutcomes(first, ExpectedManifest.AsListOfMaps(expected.GetValueOrDefault("outcomes")));
        AssertTables(connection, ExpectedManifest.AsMap(expected.GetValueOrDefault("tables")) ?? new());
        AssertSproutTablesExist(connection);
        AssertChecksum(connection, ExpectedManifest.AsListOfMaps(expected.GetValueOrDefault("checksum")));
        AssertHistory(connection, ExpectedManifest.AsListOfMaps(expected.GetValueOrDefault("history")));

        // Snapshot post-first-apply state for the idempotency assertion.
        var tableNames = (ExpectedManifest.AsMap(expected.GetValueOrDefault("tables")) ?? new()).Keys.ToList();
        var tablesAfter = SnapshotTables(connection, tableNames);
        var checksumAfter = SnapshotMeta(connection, "sprout_checksum");
        var historyAfter = SnapshotMeta(connection, "sprout_history");

        // 3.5 Second apply (idempotency).
        var mode = expected.GetValueOrDefault("second_apply") as string ?? "checksum";
        await SecondApplyAsync(connection, caseDir, mode);

        // 3.5 No state change.
        Assert.True(SnapshotEqual(SnapshotTables(connection, tableNames), tablesAfter),
            $"target tables changed after second apply ({mode})");
        Assert.True(RowsEqual(SnapshotMeta(connection, "sprout_checksum"), checksumAfter),
            "sprout_checksum changed after second apply");
        Assert.True(RowsEqual(SnapshotMeta(connection, "sprout_history"), historyAfter),
            "sprout_history changed after second apply (new history rows?)");
    }

    private static async Task SecondApplyAsync(IDbConnection connection, string caseDir, string mode)
    {
        if (mode == "entries")
        {
            // Entry-level idempotency: bypass the checksum file-skip (force path). Every
            // entry must converge to SKIPPED.
            var options = new SproutOptions { SourceDirectory = caseDir, Dialect = new SqliteDialect(), ForceApply = true };
            var result = await new SproutEngine(options).ApplyAsync(connection);
            foreach (var file in result.Files)
            {
                foreach (var entry in file.Entries)
                {
                    Assert.True(entry.Outcome == Outcome.Skipped,
                        $"second apply (entries): entry {entry.Table} must be SKIPPED, got {entry.Outcome}");
                }
            }
            return;
        }

        // Default checksum mode: a committed file must be checksum-skipped; a file that
        // FAILED first apply (no committed checksum) legitimately re-runs.
        var opts = new SproutOptions { SourceDirectory = caseDir, Dialect = new SqliteDialect() };
        var res = await new SproutEngine(opts).ApplyAsync(connection);
        foreach (var file in res.Files)
        {
            Assert.False(!file.Skipped && file.Success,
                $"second apply (checksum): file {file.Name} re-ran and succeeded; it should have been checksum-skipped");
        }
    }

    // ---- Surface 1: outcomes ----

    private static void AssertOutcomes(SproutResult result, List<Dictionary<string, object?>> expected)
    {
        var actual = new List<(string File, string Table, Dictionary<string, string> Key, string Outcome)>();
        foreach (var file in result.Files)
        {
            foreach (var entry in file.Entries)
            {
                actual.Add((file.Name, entry.Table, LowercaseKeys(entry.Key), entry.Outcome.ToUpperName()));
            }
        }

        var exp = expected.Select(e => (
            File: Comparator.AsString(e.GetValueOrDefault("file")),
            Table: Comparator.AsString(e.GetValueOrDefault("table")),
            Key: LowercaseKeys(ExpectedManifest.AsMap(e.GetValueOrDefault("key")) ?? new()),
            Outcome: Comparator.AsString(e.GetValueOrDefault("outcome")))).ToList();

        Assert.True(exp.Count == actual.Count,
            $"surface=outcomes: expected {exp.Count} entries, got {actual.Count}");
        for (var i = 0; i < exp.Count; i++)
        {
            Assert.True(OutcomeRowEqual(exp[i], actual[i]),
                $"surface=outcomes: entry {i} mismatch\n  expected: {Describe(exp[i])}\n  actual:   {Describe(actual[i])}");
        }
    }

    private static string Describe((string File, string Table, Dictionary<string, string> Key, string Outcome) r) =>
        $"{r.File}/{r.Table} {{{string.Join(",", r.Key.Select(kv => kv.Key + "=" + kv.Value))}}} {r.Outcome}";

    private static bool OutcomeRowEqual(
        (string File, string Table, Dictionary<string, string> Key, string Outcome) a,
        (string File, string Table, Dictionary<string, string> Key, string Outcome) b)
    {
        if (a.File != b.File || a.Table != b.Table || a.Outcome != b.Outcome)
        {
            return false;
        }
        if (a.Key.Count != b.Key.Count)
        {
            return false;
        }
        foreach (var kv in a.Key)
        {
            if (!b.Key.TryGetValue(kv.Key, out var v) || v != kv.Value)
            {
                return false;
            }
        }
        return true;
    }

    private static Dictionary<string, string> LowercaseKeys(IReadOnlyDictionary<string, object?> map)
    {
        var output = new Dictionary<string, string>();
        foreach (var kv in map)
        {
            output[kv.Key.ToLowerInvariant()] = Comparator.AsString(kv.Value);
        }
        return output;
    }

    // ---- Surface 2: tables ----

    private static void AssertTables(IDbConnection connection, Dictionary<string, object?> expectedTables)
    {
        foreach (var kv in expectedTables)
        {
            var expectedRows = ExpectedManifest.AsListOfMaps(kv.Value);
            var dbRows = ReadTable(connection, kv.Key);
            MatchRows("table=" + kv.Key, expectedRows, dbRows);
        }
    }

    private static void MatchRows(string surface, List<Dictionary<string, object?>> expectedRows, List<Dictionary<string, object?>> dbRows)
    {
        Assert.True(expectedRows.Count == dbRows.Count,
            $"{surface}: expected {expectedRows.Count} rows, got {dbRows.Count}");
        var sortCols = Comparator.ConcreteCols(expectedRows);
        var exp = Comparator.SortRowsByCols(expectedRows, sortCols);
        var act = Comparator.SortRowsByCols(dbRows, sortCols);

        for (var i = 0; i < exp.Count; i++)
        {
            foreach (var kv in exp[i])
            {
                var actVal = Comparator.LookupCol(act[i], kv.Key);
                Assert.True(Comparator.ValueMatches(kv.Value, actVal, kv.Key, act),
                    $"{surface}: row {i} column {kv.Key} mismatch\n  expected: {kv.Value}\n  actual:   {actVal}");
            }
        }
    }

    // ---- Surface 3: checksum ----

    private static void AssertChecksum(IDbConnection connection, List<Dictionary<string, object?>> expected)
    {
        var rows = ReadMeta(connection, "SELECT file_name, checksum FROM sprout_checksum");
        var byName = new Dictionary<string, string>();
        foreach (var row in rows)
        {
            byName[Comparator.AsString(row["file_name"])] = Comparator.AsString(row["checksum"]);
        }
        foreach (var e in expected)
        {
            var fileName = Comparator.AsString(e.GetValueOrDefault("file_name"));
            var want = Comparator.AsString(e.GetValueOrDefault("checksum"));
            switch (want)
            {
                case "$absent":
                    Assert.False(byName.ContainsKey(fileName),
                        $"checksum surface: expected $absent for {fileName}, but a row exists");
                    break;
                case "$present":
                    Assert.True(byName.TryGetValue(fileName, out var got),
                        $"checksum surface: expected $present for {fileName}, but no row exists");
                    Assert.True(Comparator.IsLowerHex32(got!),
                        $"checksum surface: {fileName} checksum {got} is not 32-char lowercase hex");
                    break;
                default:
                    Assert.True(byName.GetValueOrDefault(fileName) == want,
                        $"checksum surface: {fileName} expected {want}, got {byName.GetValueOrDefault(fileName)}");
                    break;
            }
        }
    }

    // ---- Surface 4: history ----

    private static void AssertHistory(IDbConnection connection, List<Dictionary<string, object?>> expected)
    {
        var dbRows = ReadMeta(connection, "SELECT file_name, table_name, record_key, action FROM sprout_history");
        var exp = NormHistory(expected);
        var act = NormHistory(dbRows);
        exp.Sort(HistComparer);
        act.Sort(HistComparer);
        Assert.True(exp.Count == act.Count,
            $"surface=history: expected {exp.Count} rows, got {act.Count}");
        for (var i = 0; i < exp.Count; i++)
        {
            Assert.True(exp[i] == act[i],
                $"surface=history: row {i} mismatch\n  expected: {exp[i]}\n  actual:   {act[i]}");
        }
    }

    private static List<string> NormHistory(List<Dictionary<string, object?>> rows) =>
        rows.Select(r => string.Join("", new[]
        {
            Comparator.AsString(r.GetValueOrDefault("file_name")),
            Comparator.AsString(r.GetValueOrDefault("table_name")),
            Comparator.AsString(r.GetValueOrDefault("record_key")),
            Comparator.AsString(r.GetValueOrDefault("action")),
        })).ToList();

    private static readonly Comparison<string> HistComparer = (a, b) => string.CompareOrdinal(a, b);

    // ---- Preload (§3.2) ----

    private static void ApplyPreload(IDbConnection connection, Dictionary<string, object?> preload)
    {
        var dialect = new SqliteDialect();
        foreach (var kv in preload)
        {
            foreach (var row in ExpectedManifest.AsListOfMaps(kv.Value))
            {
                var cols = row.Keys.OrderBy(k => k, StringComparer.Ordinal).ToList();
                var colSql = new List<string>();
                var phSql = new List<string>();
                var args = new List<object?>();
                var i = 0;
                foreach (var c in cols)
                {
                    i++;
                    colSql.Add(dialect.Quote(c.ToLowerInvariant()));
                    phSql.Add(dialect.Placeholder(i));
                    var v = row[c];
                    // A DECIMAL preload written as a quoted string is inserted as a real
                    // number so SQLite's NUMERIC affinity stores a number, not text
                    // (RUNNER.md §3.2 — never decided by storage accident).
                    if (v is string s && LooksNumeric(s) &&
                        decimal.TryParse(s, NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out var dec))
                    {
                        args.Add((double)dec);
                    }
                    else
                    {
                        args.Add(v);
                    }
                }
                var sql = $"INSERT INTO {dialect.Quote(kv.Key.ToLowerInvariant())} ({string.Join(", ", colSql)}) VALUES ({string.Join(", ", phSql)})";
                using var command = connection.CreateCommand();
                command.CommandText = sql;
                for (var j = 0; j < args.Count; j++)
                {
                    var p = command.CreateParameter();
                    p.ParameterName = dialect.ParameterName(j + 1);
                    p.Value = args[j] ?? DBNull.Value;
                    command.Parameters.Add(p);
                }
                command.ExecuteNonQuery();
            }
        }
    }

    private static bool LooksNumeric(string s)
    {
        s = s.Trim();
        if (s.Length == 0)
        {
            return false;
        }
        var hasDigit = false;
        foreach (var c in s)
        {
            if (!((c >= '0' && c <= '9') || c is '.' or '-' or '+' or 'e' or 'E'))
            {
                return false;
            }
            if (c >= '0' && c <= '9')
            {
                hasDigit = true;
            }
        }
        return hasDigit;
    }

    // ---- DB reads ----

    private static List<Dictionary<string, object?>> ReadTable(IDbConnection connection, string table)
    {
        var dialect = new SqliteDialect();
        return QueryRows(connection, "SELECT * FROM " + dialect.Quote(table.ToLowerInvariant()), lowerCols: false);
    }

    private static List<Dictionary<string, object?>> ReadMeta(IDbConnection connection, string sql) =>
        QueryRows(connection, sql, lowerCols: true);

    private static List<Dictionary<string, object?>> QueryRows(IDbConnection connection, string sql, bool lowerCols)
    {
        using var command = connection.CreateCommand();
        command.CommandText = sql;
        using var reader = command.ExecuteReader();
        var output = new List<Dictionary<string, object?>>();
        while (reader.Read())
        {
            var row = new Dictionary<string, object?>();
            for (var i = 0; i < reader.FieldCount; i++)
            {
                var name = lowerCols ? reader.GetName(i).ToLowerInvariant() : reader.GetName(i);
                var value = reader.GetValue(i);
                row[name] = value is DBNull ? null : value;
            }
            output.Add(row);
        }
        return output;
    }

    private static void AssertSproutTablesExist(IDbConnection connection)
    {
        foreach (var table in new[] { "sprout_checksum", "sprout_history" })
        {
            using var command = connection.CreateCommand();
            command.CommandText = "SELECT 1 FROM " + table;
            command.ExecuteScalar();
        }
    }

    // ---- Idempotency snapshots ----

    private static Dictionary<string, List<string>> SnapshotTables(IDbConnection connection, List<string> tables)
    {
        var snapshot = new Dictionary<string, List<string>>();
        foreach (var table in tables)
        {
            var rows = new List<string>();
            foreach (var row in ReadTable(connection, table))
            {
                var keys = row.Keys.OrderBy(k => k, StringComparer.Ordinal);
                rows.Add(string.Join("|", keys.Select(k => k.ToLowerInvariant() + "=" + SnapshotValue(row[k]))));
            }
            rows.Sort(StringComparer.Ordinal);
            snapshot[table] = rows;
        }
        return snapshot;
    }

    private static List<string> SnapshotMeta(IDbConnection connection, string table)
    {
        var cols = table == "sprout_history" ? "table_name, record_key, action" : "checksum";
        var sql = "SELECT file_name, " + cols + " FROM " + table;
        var rows = new List<string>();
        foreach (var row in ReadMeta(connection, sql))
        {
            var keys = row.Keys.OrderBy(k => k, StringComparer.Ordinal);
            rows.Add(string.Join("|", keys.Select(k => k + "=" + SnapshotValue(row[k]))));
        }
        rows.Sort(StringComparer.Ordinal);
        return rows;
    }

    private static string SnapshotValue(object? value)
    {
        var v = Comparator.Coalesce(value);
        if (v is null)
        {
            return " NULL";
        }
        if (Comparator.TryToDecimal(v, out var d))
        {
            return d.ToString(CultureInfo.InvariantCulture);
        }
        return Comparator.AsString(v);
    }

    private static bool SnapshotEqual(Dictionary<string, List<string>> a, Dictionary<string, List<string>> b)
    {
        if (a.Count != b.Count)
        {
            return false;
        }
        foreach (var kv in a)
        {
            if (!b.TryGetValue(kv.Key, out var other) || !RowsEqual(kv.Value, other))
            {
                return false;
            }
        }
        return true;
    }

    private static bool RowsEqual(List<string> a, List<string> b) =>
        a.Count == b.Count && a.SequenceEqual(b);

    // ---- helpers ----

    private static void ExecSchema(IDbConnection connection, string schemaSql)
    {
        foreach (var raw in StripSqlComments(schemaSql).Split(';'))
        {
            var ddl = raw.Trim();
            if (ddl.Length == 0)
            {
                continue;
            }
            using var command = connection.CreateCommand();
            command.CommandText = ddl;
            command.ExecuteNonQuery();
        }
    }

    private static string StripSqlComments(string sql)
    {
        var lines = sql.Split('\n').Select(line =>
        {
            var idx = line.IndexOf("--", StringComparison.Ordinal);
            return idx >= 0 ? line[..idx] : line;
        });
        return string.Join("\n", lines);
    }

    private static string LocateCorpus()
    {
        // Walk up from the test assembly location to find /conformance.
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir != null; i++)
        {
            var candidate = Path.Combine(dir, "conformance", "schema.sql");
            if (File.Exists(candidate))
            {
                return Path.Combine(dir, "conformance");
            }
            dir = Path.GetDirectoryName(dir);
        }
        throw new DirectoryNotFoundException("conformance corpus not found walking up from " + AppContext.BaseDirectory);
    }
}
