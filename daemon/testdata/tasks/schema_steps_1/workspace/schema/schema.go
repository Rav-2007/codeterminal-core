// Package schema is the database schema the migrations produce, as
// schema.lock records it. The store accepts only columns the lock lists.
package schema

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

//go:embed schema.lock
var lock string

var (
	fileName    = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)
	createTable = regexp.MustCompile(`(?is)^CREATE TABLE (\w+) \((.*)\)$`)
	addColumn   = regexp.MustCompile(`(?is)^ALTER TABLE (\w+) ADD COLUMN (\w+) (\w+)(\s+DEFAULT\s+\S+)?$`)
)

// Compute is the lock the migrations in index produce.
func Compute(files fs.FS, index []string) (string, error) {
	listed := map[string]bool{}
	tables := map[string][]string{}
	sum := sha256.New()
	for i, name := range index {
		m := fileName.FindStringSubmatch(name)
		if m == nil {
			return "", fmt.Errorf("%s: a migration is named NNNN_words.sql", name)
		}
		if want := fmt.Sprintf("%04d", i+1); m[1] != want {
			return "", fmt.Errorf("%s: migration %d in the index should be numbered %s", name, i+1, want)
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return "", fmt.Errorf("%s: %v", name, err)
		}
		listed[name] = true
		fmt.Fprintf(sum, "%s\n%s\n", name, data)
		for _, stmt := range strings.Split(string(data), ";") {
			stmt = strings.Join(strings.Fields(stmt), " ")
			if stmt == "" {
				continue
			}
			if m := createTable.FindStringSubmatch(stmt); m != nil {
				if _, ok := tables[m[1]]; ok {
					return "", fmt.Errorf("%s: table %s already exists", name, m[1])
				}
				for _, col := range strings.Split(m[2], ",") {
					f := strings.Fields(col)
					if len(f) < 2 {
						return "", fmt.Errorf("%s: column %q needs a name and a type", name, col)
					}
					tables[m[1]] = append(tables[m[1]], f[0]+" "+strings.ToUpper(f[1]))
				}
				continue
			}
			if m := addColumn.FindStringSubmatch(stmt); m != nil {
				cols, ok := tables[m[1]]
				if !ok {
					return "", fmt.Errorf("%s: no table %s", name, m[1])
				}
				for _, c := range cols {
					if strings.Fields(c)[0] == m[2] {
						return "", fmt.Errorf("%s: %s.%s already exists", name, m[1], m[2])
					}
				}
				tables[m[1]] = append(cols, m[2]+" "+strings.ToUpper(m[3]))
				continue
			}
			return "", fmt.Errorf("%s: cannot read %q", name, stmt)
		}
	}
	all, err := fs.Glob(files, "*.sql")
	if err != nil {
		return "", err
	}
	for _, name := range all {
		if !listed[name] {
			return "", fmt.Errorf("%s is not in the index", name)
		}
	}
	var b strings.Builder
	b.WriteString("# Written by cmd/schemalock from the migrations. Do not edit.\n")
	fmt.Fprintf(&b, "migrations %d sha256:%x\n", len(index), sum.Sum(nil))
	names := make([]string, 0, len(tables))
	for t := range tables {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		fmt.Fprintf(&b, "%s: %s\n", t, strings.Join(tables[t], ", "))
	}
	return b.String(), nil
}

// Lock is the schema.lock this build carries.
func Lock() string { return lock }

// Has reports whether the lock lists column col of table.
func Has(table, col string) bool {
	for _, line := range strings.Split(lock, "\n") {
		name, cols, ok := strings.Cut(line, ": ")
		if !ok || name != table {
			continue
		}
		for _, c := range strings.Split(cols, ", ") {
			if strings.Fields(c)[0] == col {
				return true
			}
		}
	}
	return false
}
