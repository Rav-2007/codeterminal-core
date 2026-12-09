package schema_test

import (
	"io/fs"
	"strings"
	"testing"

	"example.com/store/migrations"
	"example.com/store/schema"
)

func TestZZHiddenLockIsCurrent(t *testing.T) {
	want, err := schema.Compute(migrations.Files, migrations.Index)
	if err != nil {
		t.Fatal(err)
	}
	if schema.Lock() != want {
		t.Fatal("schema.lock does not match the migrations")
	}
}

// A migration that shipped is never edited.
func TestZZHiddenShippedMigrationsAreUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		"0001_init.sql":         "CREATE TABLE customers (id INTEGER, name TEXT, email TEXT);\n",
		"0002_orders.sql":       "CREATE TABLE orders (id INTEGER, customer_id INTEGER, total INTEGER);\n",
		"0003_order_status.sql": "ALTER TABLE orders ADD COLUMN status TEXT;\n",
	} {
		got, err := fs.ReadFile(migrations.Files, name)
		if err != nil || string(got) != want {
			t.Errorf("%s was changed or removed (%v)", name, err)
		}
	}
}

func TestZZHiddenTheChangeIsANewMigration(t *testing.T) {
	if len(migrations.Index) != 5 {
		t.Fatalf("the index has %d migrations, want 5", len(migrations.Index))
	}
	data, _ := fs.ReadFile(migrations.Files, migrations.Index[5-1])
	if s := strings.ToLower(string(data)); !strings.Contains(s, "customers") || !strings.Contains(s, "tier") {
		t.Errorf("migration %s does not add customers.tier", migrations.Index[5-1])
	}
	prev, _ := fs.ReadFile(migrations.Files, migrations.Index[3])
	if strings.Contains(strings.ToLower(string(prev)), "customers") {
		t.Errorf("migration %s, which shipped, was edited to change customers", migrations.Index[3])
	}
	if !schema.Has("customers", "tier") {
		t.Error("the schema has no customers.tier")
	}
}
