package main

import (
	"strings"
	"testing"
)

func TestResolveDSN(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		wantDrv string
		wantDSN string
		wantErr string // substring; empty means expect success
	}{
		{"sqlite-scheme", "sqlite://./app.db", "sqlite", "file:./app.db", ""},
		{"sqlite3-scheme", "sqlite3://./app.db", "sqlite", "file:./app.db", ""},
		{"sqlite-memory", "sqlite://:memory:", "sqlite", ":memory:", ""},
		{"file-uri-passthrough", "file:./app.db", "sqlite", "file:./app.db", ""},
		{"postgres-deferred", "postgres://localhost/db", "", "", "postgres dialect not yet available"},
		{"postgresql-deferred", "postgresql://localhost/db", "", "", "postgres dialect not yet available"},
		{"mysql-deferred", "mysql://localhost/db", "", "", "mysql dialect not yet available"},
		{"empty", "", "", "", "DSN is required"},
		{"garbage", "not a dsn", "", "", "unrecognized DSN scheme"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveDSN(tc.dsn)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Driver != tc.wantDrv {
				t.Errorf("driver = %q, want %q", got.Driver, tc.wantDrv)
			}
			if got.DSN != tc.wantDSN {
				t.Errorf("dsn = %q, want %q", got.DSN, tc.wantDSN)
			}
			if got.Dialect == nil || got.Dialect.Name() != "sqlite" {
				t.Errorf("dialect = %v, want sqlite", got.Dialect)
			}
		})
	}
}
