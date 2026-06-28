using System;
using System.Collections;
using System.Collections.Generic;
using System.Data;
using System.Data.Common;
using System.Globalization;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

namespace Sprout;

/// <summary>
/// Runs a file's entries against an open command surface. The executor never owns
/// the transaction boundary — the caller (engine) begins/commits/rolls back. Every
/// value is bound via a <see cref="DbParameter"/> sourced through the dialect seam;
/// the engine never interpolates values into SQL.
/// </summary>
internal sealed class Executor
{
    private readonly IDialect _dialect;
    private readonly bool _recordHistory;

    public Executor(IDialect dialect, bool recordHistory)
    {
        _dialect = dialect;
        _recordHistory = recordHistory;
    }

    /// <summary>
    /// Run a file's entries in document order. Returns the per-entry results and
    /// whether the file succeeded (false on the first FAILED entry, at which point
    /// processing stops). Does NOT manage the transaction boundary.
    /// </summary>
    public async Task<(List<EntryResult> Entries, bool Success)> ExecuteEntriesAsync(
        IDbConnection connection, IDbTransaction transaction, SeedFile file, CancellationToken ct)
    {
        var results = new List<EntryResult>(file.Entries.Count);
        foreach (var entry in file.Entries)
        {
            ct.ThrowIfCancellationRequested();
            var result = await ExecuteEntryAsync(connection, transaction, entry, ct).ConfigureAwait(false);
            results.Add(result);
            if (result.Outcome == Outcome.Failed)
            {
                return (results, false);
            }
            if (_recordHistory && result.Outcome != Outcome.Skipped)
            {
                await WriteHistoryAsync(connection, transaction, file.Name, entry, result, ct)
                    .ConfigureAwait(false);
            }
        }
        return (results, true);
    }

    private async Task<EntryResult> ExecuteEntryAsync(
        IDbConnection connection, IDbTransaction transaction, SeedEntry entry, CancellationToken ct)
    {
        try
        {
            return entry.Action switch
            {
                SeedAction.Upsert => await ExecuteUpsertAsync(connection, transaction, entry, ct).ConfigureAwait(false),
                SeedAction.Create => await ExecuteCreateAsync(connection, transaction, entry, ct).ConfigureAwait(false),
                SeedAction.Delete => await ExecuteDeleteAsync(connection, transaction, entry, ct).ConfigureAwait(false),
                _ => Failed(entry, SafeIdentity(entry)),
            };
        }
        catch (SproutEntryException)
        {
            // Any entry-level hard failure (missing FK, non-scalar criterion, missing
            // key field) yields FAILED → file rollback (format.md §5.2, §10).
            return Failed(entry, SafeIdentity(entry));
        }
        catch (DbException)
        {
            // A DB error inside any branch yields FAILED for that entry (format.md §5.2).
            return Failed(entry, SafeIdentity(entry));
        }
    }

    private async Task<EntryResult> ExecuteUpsertAsync(
        IDbConnection connection, IDbTransaction transaction, SeedEntry entry, CancellationToken ct)
    {
        var identity = LookupValues(entry);
        var resolved = await ResolveReferencesAsync(connection, transaction, entry.Data, ct).ConfigureAwait(false);
        var existing = await FindRecordAsync(connection, transaction, entry.Table, identity, ct).ConfigureAwait(false);
        if (existing != null)
        {
            var changes = DetectChanges(existing, resolved);
            if (changes.IsEmpty)
            {
                return OutcomeResult(entry, identity, Outcome.Skipped);
            }
            await UpdateRecordAsync(connection, transaction, entry.Table, identity, changes, ct).ConfigureAwait(false);
            return OutcomeResult(entry, identity, Outcome.Updated);
        }
        await InsertRecordAsync(connection, transaction, entry.Table, resolved, ct).ConfigureAwait(false);
        return OutcomeResult(entry, identity, Outcome.Inserted);
    }

    private async Task<EntryResult> ExecuteCreateAsync(
        IDbConnection connection, IDbTransaction transaction, SeedEntry entry, CancellationToken ct)
    {
        var identity = LookupValues(entry);
        // CREATE checks existence BEFORE resolving FK directives (format.md §5.2).
        var existing = await FindRecordAsync(connection, transaction, entry.Table, identity, ct).ConfigureAwait(false);
        if (existing != null)
        {
            return OutcomeResult(entry, identity, Outcome.Skipped);
        }
        var resolved = await ResolveReferencesAsync(connection, transaction, entry.Data, ct).ConfigureAwait(false);
        await InsertRecordAsync(connection, transaction, entry.Table, resolved, ct).ConfigureAwait(false);
        return OutcomeResult(entry, identity, Outcome.Inserted);
    }

    private async Task<EntryResult> ExecuteDeleteAsync(
        IDbConnection connection, IDbTransaction transaction, SeedEntry entry, CancellationToken ct)
    {
        // DELETE identity is the match map; key is ignored (format.md §5.2).
        var identity = LowercaseOrdered(entry.Match);
        if (identity.IsEmpty)
        {
            // Empty/absent match → SKIPPED; never delete all rows (format.md §5.2).
            return OutcomeResult(entry, identity, Outcome.Skipped);
        }
        var existing = await FindRecordAsync(connection, transaction, entry.Table, identity, ct).ConfigureAwait(false);
        if (existing == null)
        {
            return OutcomeResult(entry, identity, Outcome.Skipped);
        }
        await DeleteRecordAsync(connection, transaction, entry.Table, identity, ct).ConfigureAwait(false);
        return OutcomeResult(entry, identity, Outcome.Deleted);
    }

    /// <summary>
    /// Build the identity (key→value) map for an upsert/create entry, reading the key
    /// fields from data with their names case-folded to lowercase (format.md §7). A
    /// missing key field is an entry-level hard failure (§4.1.2).
    /// </summary>
    private static OrderedMap LookupValues(SeedEntry entry)
    {
        var identity = new OrderedMap();
        foreach (var k in entry.KeyFields)
        {
            if (!entry.Data.TryGet(k, out var v))
            {
                throw new MissingKeyFieldException(entry.Table, k);
            }
            identity.Put(k.ToLowerInvariant(), v);
        }
        return identity;
    }

    /// <summary>
    /// FK resolution (format.md §8) plus case-folding (§7). A field whose value is a
    /// dictionary is an FK directive: look up the referenced row's id and emit
    /// <c>&lt;field&gt;_id</c>; otherwise pass the scalar through, key lowercased.
    /// </summary>
    private async Task<OrderedMap> ResolveReferencesAsync(
        IDbConnection connection, IDbTransaction transaction, OrderedMap data, CancellationToken ct)
    {
        var resolved = new OrderedMap();
        foreach (var field in data.Keys)
        {
            var value = data.Get(field);
            if (value is IDictionary refMap)
            {
                var id = await ResolveForeignKeyAsync(connection, transaction, field, refMap, ct).ConfigureAwait(false);
                resolved.Put((field + "_id").ToLowerInvariant(), id);
            }
            else
            {
                resolved.Put(field.ToLowerInvariant(), value);
            }
        }
        return resolved;
    }

    /// <summary>
    /// Issue <c>SELECT id FROM &lt;field&gt; WHERE &lt;criteria AND-ed&gt;</c> and return
    /// the referenced id. Criteria values MUST be scalar; a missing row or non-scalar
    /// criterion is an entry-level hard failure (format.md §8).
    /// </summary>
    private async Task<object?> ResolveForeignKeyAsync(
        IDbConnection connection, IDbTransaction transaction, string field, IDictionary criteria, CancellationToken ct)
    {
        var crit = new OrderedMap();
        foreach (DictionaryEntry pair in criteria)
        {
            var key = pair.Key?.ToString() ?? "";
            var value = pair.Value;
            if (value is IDictionary || value is IList)
            {
                throw new NonScalarCriterionException(field, key);
            }
            crit.Put(key.ToLowerInvariant(), value);
        }

        var (found, value2) = await FindColumnAsync(connection, transaction, field, crit, "id", ct).ConfigureAwait(false);
        if (!found)
        {
            throw new ForeignKeyNotFoundException(field);
        }
        return value2;
    }

    /// <summary>
    /// SELECT * from <paramref name="table"/> matching the identity, returning the row
    /// with lowercased column names, or null if absent.
    /// </summary>
    private async Task<OrderedMap?> FindRecordAsync(
        IDbConnection connection, IDbTransaction transaction, string table, OrderedMap where, CancellationToken ct)
    {
        var (sql, args) = SelectSql(table, "*", where);
        using var command = CreateCommand(connection, transaction, sql, args);
        using var reader = await ExecuteReaderAsync(command, ct).ConfigureAwait(false);
        if (!await ReadAsync(reader, ct).ConfigureAwait(false))
        {
            return null;
        }
        var row = new OrderedMap();
        for (var i = 0; i < reader.FieldCount; i++)
        {
            row.Put(reader.GetName(i).ToLowerInvariant(), reader.GetValue(i));
        }
        return row;
    }

    /// <summary>SELECT a single column matching <paramref name="where"/>; returns the first row's value.</summary>
    private async Task<(bool Found, object? Value)> FindColumnAsync(
        IDbConnection connection, IDbTransaction transaction, string table, OrderedMap where, string column, CancellationToken ct)
    {
        var (sql, args) = SelectSql(table, _dialect.Quote(column.ToLowerInvariant()), where);
        using var command = CreateCommand(connection, transaction, sql, args);
        using var reader = await ExecuteReaderAsync(command, ct).ConfigureAwait(false);
        if (!await ReadAsync(reader, ct).ConfigureAwait(false))
        {
            return (false, null);
        }
        return (true, reader.GetValue(0));
    }

    /// <summary>
    /// Build <c>SELECT &lt;cols&gt; FROM &lt;table&gt; [WHERE c1 = $p1 AND ...]</c> with the
    /// table and identity columns always-quoted (§14) and lowercased.
    /// </summary>
    private (string Sql, List<object?> Args) SelectSql(string table, string cols, OrderedMap where)
    {
        var sb = new StringBuilder();
        sb.Append("SELECT ").Append(cols)
          .Append(" FROM ").Append(_dialect.Quote(table.ToLowerInvariant()));
        var args = new List<object?>(where.Count);
        if (!where.IsEmpty)
        {
            sb.Append(" WHERE ");
            for (var i = 0; i < where.Keys.Count; i++)
            {
                if (i > 0)
                {
                    sb.Append(" AND ");
                }
                var c = where.Keys[i];
                sb.Append(_dialect.Quote(c)).Append(" = ").Append(_dialect.Placeholder(i + 1));
                args.Add(where.Get(c));
            }
        }
        return (sb.ToString(), args);
    }

    /// <summary>
    /// INSERT INTO &lt;table&gt; (cols...) VALUES ($p...) in declaration order (format.md §9).
    /// </summary>
    private async Task InsertRecordAsync(
        IDbConnection connection, IDbTransaction transaction, string table, OrderedMap data, CancellationToken ct)
    {
        var sb = new StringBuilder();
        sb.Append("INSERT INTO ").Append(_dialect.Quote(table.ToLowerInvariant())).Append(" (");
        var args = new List<object?>(data.Count);
        for (var i = 0; i < data.Keys.Count; i++)
        {
            if (i > 0)
            {
                sb.Append(", ");
            }
            sb.Append(_dialect.Quote(data.Keys[i]));
        }
        sb.Append(") VALUES (");
        for (var i = 0; i < data.Keys.Count; i++)
        {
            if (i > 0)
            {
                sb.Append(", ");
            }
            sb.Append(_dialect.Placeholder(i + 1));
            args.Add(data.Get(data.Keys[i]));
        }
        sb.Append(')');
        using var command = CreateCommand(connection, transaction, sb.ToString(), args);
        await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
    }

    /// <summary>
    /// UPDATE &lt;table&gt; SET &lt;changed cols&gt; WHERE &lt;identity&gt; in declaration order
    /// (format.md §9). Only changed fields appear in SET.
    /// </summary>
    private async Task UpdateRecordAsync(
        IDbConnection connection, IDbTransaction transaction, string table, OrderedMap where, OrderedMap changes, CancellationToken ct)
    {
        var sb = new StringBuilder();
        sb.Append("UPDATE ").Append(_dialect.Quote(table.ToLowerInvariant())).Append(" SET ");
        var args = new List<object?>(changes.Count + where.Count);
        var p = 0;
        for (var i = 0; i < changes.Keys.Count; i++)
        {
            if (i > 0)
            {
                sb.Append(", ");
            }
            p++;
            var c = changes.Keys[i];
            sb.Append(_dialect.Quote(c)).Append(" = ").Append(_dialect.Placeholder(p));
            args.Add(changes.Get(c));
        }
        sb.Append(" WHERE ");
        for (var i = 0; i < where.Keys.Count; i++)
        {
            if (i > 0)
            {
                sb.Append(" AND ");
            }
            p++;
            var c = where.Keys[i];
            sb.Append(_dialect.Quote(c)).Append(" = ").Append(_dialect.Placeholder(p));
            args.Add(where.Get(c));
        }
        using var command = CreateCommand(connection, transaction, sb.ToString(), args);
        await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
    }

    /// <summary>DELETE FROM &lt;table&gt; WHERE &lt;identity&gt;.</summary>
    private async Task DeleteRecordAsync(
        IDbConnection connection, IDbTransaction transaction, string table, OrderedMap where, CancellationToken ct)
    {
        var sb = new StringBuilder();
        sb.Append("DELETE FROM ").Append(_dialect.Quote(table.ToLowerInvariant())).Append(" WHERE ");
        var args = new List<object?>(where.Count);
        for (var i = 0; i < where.Keys.Count; i++)
        {
            if (i > 0)
            {
                sb.Append(" AND ");
            }
            var c = where.Keys[i];
            sb.Append(_dialect.Quote(c)).Append(" = ").Append(_dialect.Placeholder(i + 1));
            args.Add(where.Get(c));
        }
        using var command = CreateCommand(connection, transaction, sb.ToString(), args);
        await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
    }

    /// <summary>
    /// The resolved fields whose value differs from the existing row, by the §6 value
    /// comparator, in declaration order.
    /// </summary>
    private static OrderedMap DetectChanges(OrderedMap existing, OrderedMap resolved)
    {
        var changes = new OrderedMap();
        foreach (var field in resolved.Keys)
        {
            var newVal = resolved.Get(field);
            existing.TryGet(field, out var oldVal);
            if (!ValueEquality.ValuesEqual(oldVal, newVal))
            {
                changes.Put(field, newVal);
            }
        }
        return changes;
    }

    private static OrderedMap LowercaseOrdered(OrderedMap map)
    {
        var output = new OrderedMap();
        foreach (var k in map.Keys)
        {
            output.Put(k.ToLowerInvariant(), map.Get(k));
        }
        return output;
    }

    /// <summary>
    /// Insert one <c>sprout_history</c> row for a non-SKIPPED entry, with record_key as
    /// canonical JSON in identity declaration order (format.md §11).
    /// </summary>
    private async Task WriteHistoryAsync(
        IDbConnection connection, IDbTransaction transaction, string fileName, SeedEntry entry, EntryResult result, CancellationToken ct)
    {
        var identity = new OrderedMap();
        foreach (var k in result.KeyOrder)
        {
            identity.Put(k, result.Key[k]);
        }
        var recordKey = RecordKey.Serialize(identity);
        var sql = "INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (" +
                  _dialect.Placeholder(1) + ", " + _dialect.Placeholder(2) + ", " +
                  _dialect.Placeholder(3) + ", " + _dialect.Placeholder(4) + ")";
        var args = new List<object?> { fileName, entry.Table, recordKey, result.Outcome.ToActionName() };
        using var command = CreateCommand(connection, transaction, sql, args);
        await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
    }

    /// <summary>Write (or update) the <c>sprout_checksum</c> row for a fully-applied file (format.md §12).</summary>
    public async Task UpsertChecksumAsync(
        IDbConnection connection, IDbTransaction transaction, string fileName, string sum, CancellationToken ct)
    {
        var exists = await StoredChecksumAsync(connection, transaction, fileName, ct).ConfigureAwait(false);
        string sql;
        List<object?> args;
        if (exists.Found)
        {
            sql = "UPDATE sprout_checksum SET checksum = " + _dialect.Placeholder(1) +
                  ", applied_at = CURRENT_TIMESTAMP WHERE file_name = " + _dialect.Placeholder(2);
            args = new List<object?> { sum, fileName };
        }
        else
        {
            sql = "INSERT INTO sprout_checksum (file_name, checksum) VALUES (" +
                  _dialect.Placeholder(1) + ", " + _dialect.Placeholder(2) + ")";
            args = new List<object?> { fileName, sum };
        }
        using var command = CreateCommand(connection, transaction, sql, args);
        await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
    }

    /// <summary>Read the stored checksum for <paramref name="fileName"/>.</summary>
    public async Task<(bool Found, string Checksum)> StoredChecksumAsync(
        IDbConnection connection, IDbTransaction transaction, string fileName, CancellationToken ct)
    {
        var sql = "SELECT checksum FROM sprout_checksum WHERE file_name = " + _dialect.Placeholder(1);
        using var command = CreateCommand(connection, transaction, sql, new List<object?> { fileName });
        using var reader = await ExecuteReaderAsync(command, ct).ConfigureAwait(false);
        if (!await ReadAsync(reader, ct).ConfigureAwait(false))
        {
            return (false, "");
        }
        var value = reader.GetValue(0);
        return (true, value?.ToString() ?? "");
    }

    /// <summary>Run the dialect's idempotent metadata DDL (format.md §11).</summary>
    public async Task EnsureMetadataAsync(
        IDbConnection connection, IDbTransaction? transaction, CancellationToken ct)
    {
        foreach (var ddl in _dialect.MetadataDdl())
        {
            using var command = CreateCommand(connection, transaction, ddl, new List<object?>());
            await ExecuteNonQueryAsync(command, ct).ConfigureAwait(false);
        }
    }

    // ---- ADO.NET helpers ----

    /// <summary>
    /// Create a command on <paramref name="connection"/>, join <paramref name="transaction"/>
    /// when supplied, and bind every value as a <see cref="DbParameter"/> through the
    /// dialect seam — never interpolated into SQL.
    /// </summary>
    private IDbCommand CreateCommand(
        IDbConnection connection, IDbTransaction? transaction, string sql, IReadOnlyList<object?> args)
    {
        var command = connection.CreateCommand();
        command.CommandText = sql;
        if (transaction != null)
        {
            command.Transaction = transaction;
        }
        for (var i = 0; i < args.Count; i++)
        {
            var parameter = command.CreateParameter();
            parameter.ParameterName = _dialect.ParameterName(i + 1);
            BindValue(parameter, args[i]);
            command.Parameters.Add(parameter);
        }
        return command;
    }

    /// <summary>
    /// Bind one value. NULL binds <see cref="DBNull.Value"/> (never CLR null);
    /// a decimal hints <see cref="DbType.Decimal"/> with scale unspecified so the
    /// column's declared scale governs storage (csharp-lib-spec — bind side).
    /// </summary>
    /// <remarks>
    /// <para>
    /// <b>Numeric-string coercion (driver-layer, dialect-seam §3).</b> The YAML loader
    /// surfaces every scalar as a <see cref="string"/> (e.g. <c>price: 1299.99</c> →
    /// <c>"1299.99"</c>, an FK-resolved id → <c>"1"</c>). On a dynamically-typed
    /// (SQLite) or lenient (MySQL) backend a text parameter coerces into a numeric
    /// column transparently. PostgreSQL is strict: Npgsql sends a CLR string as
    /// <c>text</c>, and Postgres refuses <c>text → numeric/bigint</c> in a VALUES
    /// expression. So a numeric-looking string is bound as its canonical numeric CLR
    /// type — exact <see cref="decimal"/> for fractional/large values, <see cref="long"/>
    /// for integers — which every provider sends as a numeric type the column accepts.
    /// This is value-preserving: change detection (<see cref="ValueEquality"/>) is
    /// value-based, and it mirrors the Go engine, whose yaml.v3 hands native numerics to
    /// the same bind path. Non-numeric strings (codes like <c>laptop-1</c>, identity
    /// keys like <c>acme</c>) pass through unchanged as <c>text</c>.
    /// </para>
    /// </remarks>
    private static void BindValue(IDataParameter parameter, object? value)
    {
        if (value is null || value is DBNull)
        {
            parameter.Value = DBNull.Value;
            return;
        }
        if (value is string s && TryCoerceNumericString(s, out var numeric))
        {
            value = numeric;
        }
        if (value is decimal)
        {
            parameter.DbType = DbType.Decimal;
        }
        parameter.Value = value;
    }

    /// <summary>
    /// Coerce a numeric-looking seed string into its canonical numeric CLR type so a
    /// strict provider (Npgsql) sends a numeric parameter, not <c>text</c>. An integer
    /// that fits <see cref="long"/> binds as <see cref="long"/>; anything else with a
    /// decimal point / exponent binds as <see cref="decimal"/>. Returns false for any
    /// string that is not a self-contained number (left as <c>text</c>).
    /// </summary>
    private static bool TryCoerceNumericString(string s, out object numeric)
    {
        numeric = s;
        var t = s.Trim();
        if (t.Length == 0)
        {
            return false;
        }
        // An integer with no fractional/exponent part binds as long so it lands in a
        // BIGINT/INTEGER column (e.g. an FK-resolved id, sort_order).
        if (long.TryParse(t, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out var l))
        {
            numeric = l;
            return true;
        }
        // Fractional or exponent-bearing numbers bind as exact decimal (no binary-float
        // artifacts); scale is governed by the column.
        if (decimal.TryParse(t, NumberStyles.Number | NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out var d))
        {
            numeric = d;
            return true;
        }
        return false;
    }

    private static async Task<DbDataReader> ExecuteReaderAsync(IDbCommand command, CancellationToken ct)
    {
        if (command is DbCommand dbCommand)
        {
            return await dbCommand.ExecuteReaderAsync(ct).ConfigureAwait(false);
        }
        // No true async surface: run the sync method inline within the async path.
        return (DbDataReader)command.ExecuteReader();
    }

    private static async Task<int> ExecuteNonQueryAsync(IDbCommand command, CancellationToken ct)
    {
        if (command is DbCommand dbCommand)
        {
            return await dbCommand.ExecuteNonQueryAsync(ct).ConfigureAwait(false);
        }
        return command.ExecuteNonQuery();
    }

    private static async Task<bool> ReadAsync(IDataReader reader, CancellationToken ct)
    {
        if (reader is DbDataReader dbReader)
        {
            return await dbReader.ReadAsync(ct).ConfigureAwait(false);
        }
        return reader.Read();
    }

    // ---- EntryResult construction helpers ----

    private static EntryResult OutcomeResult(SeedEntry entry, OrderedMap identity, Outcome outcome) =>
        new(entry.Table, outcome, identity.ToDictionary(), new List<string>(identity.Keys));

    private static EntryResult Failed(SeedEntry entry, OrderedMap identity) =>
        new(entry.Table, Outcome.Failed, identity.ToDictionary(), new List<string>(identity.Keys));

    /// <summary>
    /// Best-effort identity for a FAILED entry's reporting, tolerating a missing key
    /// field (used only for the result key, never SQL).
    /// </summary>
    private static OrderedMap SafeIdentity(SeedEntry entry)
    {
        if (entry.Action == SeedAction.Delete)
        {
            return LowercaseOrdered(entry.Match);
        }
        var identity = new OrderedMap();
        foreach (var k in entry.KeyFields)
        {
            entry.Data.TryGet(k, out var v);
            identity.Put(k.ToLowerInvariant(), v);
        }
        return identity;
    }
}
