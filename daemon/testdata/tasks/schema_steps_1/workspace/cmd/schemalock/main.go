// Command schemalock rewrites schema/schema.lock from the migrations. Run it
// from the module root after adding a migration.
package main

import (
	"log"
	"os"

	"example.com/store/migrations"
	"example.com/store/schema"
)

func main() {
	lock, err := schema.Compute(migrations.Files, migrations.Index)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("schema/schema.lock", []byte(lock), 0o644); err != nil {
		log.Fatal(err)
	}
}
