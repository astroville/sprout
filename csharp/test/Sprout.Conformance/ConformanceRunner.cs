using System;
using System.Collections.Generic;
using System.Data;
using System.Globalization;
using System.Linq;
using System.Threading.Tasks;
using Xunit;

namespace Sprout.Conformance;

/// <summary>
/// The dialect-agnostic conformance runner (RUNNER.md §3–§4). It runs one case end
/// to end against an open <see cref="IDbConnection"/> with a supplied
/// <see cref="IDialect"/>: reset to a clean schema, preload, first apply, four-surface
/// diff against the SAME <c>expected.yaml</c>, then second-apply idempotency.
/// </summary>
/// <remarks>
/// The SQLite, Postgres, and MySQL harnesses all call <see cref="RunCaseAsync"/> so
/// every engine surface is diffed identically. Only three things vary across them and
/// are passed in: the dialect, the per-case schema reset, and whether DECIMAL preload
/// values must be bound as a real number (SQLite NUMERIC affinity) or as an exact
/// <see cref="decimal"/> (real Postgres/MySQL DECIMAL columns).
/// </remarks>
internal sealed class ConformanceRunner
{
    private readonly IDialect _dialect;
    private readonly bool _preloadDecimalAsDouble;

    /// <param name="dialect">The dialect under test.</param>
    /// <param name="preloadDecimalAsDouble">
    /// SQLite stores DECIMAL with NUMERIC affinity, so a quoted-string preload must be
    /// bound as a real number (double) to land as a number, not text. Real Postgres /
    /// MySQL DECIMAL columns parse an exact <see cref="decimal"/> with no rounding, so
    /// the runner binds the value as <see cref="decimal"/> there.
    /// </param>
    public ConformanceRunner(IDialect dialect, bool preloadDecimalAsDouble)
    {
        _dialect = dialect;
        _preloadDecimalAsDouble = preloadDecimalAsDouble;
    }

    /// <summary>
    /// Run one case against an already-reset, schema-loaded connection. The caller is
    /// responsible for resetting the schema (DROP + reload the dialect's variant)
    /// before calling, since the reset is dialect-specific; everything after is shared.
    /// </summary>
    public async Task RunCaseAsync(IDbConnection connection, string caseDir)
    {
        var expected = ExpectedManifest.Read(caseDir);

        if (ExpectedManifest.AsMap(expected.GetValueOrDefault("preload")) is { } preload)
        {
            ApplyPreload(connection, preload);
        }

        var options = new SproutOptions { SourceDirectory = caseDir, Dialect = _dialect };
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

    private async Task SecondApplyAsync(IDbConnection connection, string caseDir, string mode)
    {
        if (mode == "entries")
        {
            // Entry-level idempotency: bypass the checksum file-skip (force path). Every
            // entry must converge to SKIPPED.
            var options = new SproutOptions { SourceDirectory = caseDir, Dialect = _dialect, ForceApply = true };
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
        var opts = new SproutOptions { SourceDirectory = caseDir, Dialect = _dialect };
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

    private void AssertTables(IDbConnection connection, Dictionary<string, object?> expectedTables)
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
        rows.Select(r => string.Join("", new[]
        {
            Comparator.AsString(r.GetValueOrDefault("file_name")),
            Comparator.AsString(r.GetValueOrDefault("table_name")),
            Comparator.AsString(r.GetValueOrDefault("record_key")),
            Comparator.AsString(r.GetValueOrDefault("action")),
        })).ToList();

    private static readonly Comparison<string> HistComparer = (a, b) => string.CompareOrdinal(a, b);

    // ---- Preload (§3.2) ----

    private void ApplyPreload(IDbConnection connection, Dictionary<string, object?> preload)
    {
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
                    colSql.Add(_dialect.Quote(c.ToLowerInvariant()));
                    phSql.Add(_dialect.Placeholder(i));
                    args.Add(CoercePreloadValue(row[c]));
                }
                var sql = $"INSERT INTO {_dialect.Quote(kv.Key.ToLowerInvariant())} ({string.Join(", ", colSql)}) VALUES ({string.Join(", ", phSql)})";
                using var command = connection.CreateCommand();
                command.CommandText = sql;
                for (var j = 0; j < args.Count; j++)
                {
                    var p = command.CreateParameter();
                    p.ParameterName = _dialect.ParameterName(j + 1);
                    var v = args[j];
                    if (v is decimal)
                    {
                        p.DbType = DbType.Decimal;
                    }
                    p.Value = v ?? DBNull.Value;
                    command.Parameters.Add(p);
                }
                command.ExecuteNonQuery();
            }
        }
    }

    /// <summary>
    /// Coerce a preload scalar so a DECIMAL preload written as a quoted string lands as
    /// an exact number, not text (RUNNER.md §3.2 — never decided by storage accident).
    /// SQLite needs a real number (double) for NUMERIC affinity; real Postgres / MySQL
    /// DECIMAL columns take an exact <see cref="decimal"/>.
    /// </summary>
    private object? CoercePreloadValue(object? v)
    {
        if (v is string s && LooksNumeric(s) &&
            decimal.TryParse(s, NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out var dec))
        {
            return _preloadDecimalAsDouble ? (double)dec : dec;
        }
        return v;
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

    private List<Dictionary<string, object?>> ReadTable(IDbConnection connection, string table) =>
        QueryRows(connection, "SELECT * FROM " + _dialect.Quote(table.ToLowerInvariant()), lowerCols: false);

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

    private Dictionary<string, List<string>> SnapshotTables(IDbConnection connection, List<string> tables)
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
}
