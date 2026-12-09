package schema_test

import (
	"testing"

	"example.com/store/migrations"
	"example.com/store/schema"
)

func TestLockMatchesTheMigrations(t *testing.T) {
	want, err := schema.Compute(migrations.Files, migrations.Index)
	if err != nil {
		t.Fatal(err)
	}
	if schema.Lock() != want {
		t.Fatal("schema.lock does not match the migrations")
	}
}
