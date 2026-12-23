package dbupgrade

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSnapshotAndMigrationRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.sqlite")
	live, err := Open(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	_, err = live.Exec(`PRAGMA journal_mode=WAL;
		CREATE TABLE products (id INTEGER PRIMARY KEY, units INTEGER);
		INSERT INTO products VALUES (12, 42);
		PRAGMA user_version=6;`)
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "staged.sqlite")
	if err := Snapshot(ctx, path, staged); err != nil {
		t.Fatal(err)
	}
	first := step{6, 7, "ALTER TABLE products RENAME COLUMN units TO quantity"}
	broken := step{7, 8, "UPDATE products SET quantity=0; INSERT INTO missing VALUES (1);"}
	if err := migrate(ctx, staged, 6, 8, []step{first, broken}); err == nil {
		t.Fatal("expected second migration failure")
	}
	check := func(path, column string, version int) {
		t.Helper()
		db, err := Open(path, "ro")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var quantity, schema int
		if err := db.QueryRow("SELECT " + column + " FROM products WHERE id=12").Scan(&quantity); err != nil || quantity != 42 {
			t.Fatalf("quantity = %d, %v", quantity, err)
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema != version {
			t.Fatalf("schema = %d, %v", schema, err)
		}
	}
	check(path, "units", 6)
	check(staged, "quantity", 7)
	if err := migrate(ctx, staged, 7, 8, []step{{7, 8, "CREATE INDEX products_quantity ON products(quantity)"}}); err != nil {
		t.Fatal(err)
	}
	check(staged, "quantity", 8)
}
