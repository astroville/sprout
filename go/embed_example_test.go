package sprout_test

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	sprout "github.com/bdwheeler/sprout/go"
	_ "modernc.org/sqlite"
)

// testdata/db/seed holds an embedded seeds.list + V01_seed.yaml so this example
// both documents go:embed usage and exercises the WithFS discovery path.
//
//go:embed testdata/db/seed/*.yaml testdata/db/seed/seeds.list
var seeds embed.FS

// ExampleApply_embed shows shipping seeds inside the application binary via
// go:embed and applying them with WithFS — no runtime filesystem dependency.
func ExampleApply_embed() {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE category (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        code TEXT UNIQUE NOT NULL,
        name TEXT NOT NULL,
        sort_order INTEGER DEFAULT 0)`); err != nil {
		panic(err)
	}

	results, err := sprout.Apply(context.Background(), db,
		sprout.WithFS(seeds, "testdata/db/seed"),
		sprout.WithDialect(sprout.SQLiteDialect{}))
	if err != nil {
		panic(err)
	}

	for _, f := range results.Files {
		for _, e := range f.Entries {
			fmt.Printf("%s %s %s\n", f.Name, e.Table, e.Outcome)
		}
	}
	// Output:
	// V01_seed category INSERTED
}
