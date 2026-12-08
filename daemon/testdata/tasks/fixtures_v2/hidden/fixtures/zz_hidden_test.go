package fixtures

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type item struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	PriceCents int64    `json:"price_cents"`
	Currency   string   `json:"currency"`
	Tags       []string `json:"tags"`
}

func load(t *testing.T, name string) []item {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var items []item
	if err := json.Unmarshal(data, &items); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return items
}

func TestHiddenItemsAreConverted(t *testing.T) {
	got, want := load(t, "items.v2.json"), load(t, "zz_expected_v2.json")
	if len(got) != len(want) {
		t.Fatalf("%d items, want %d", len(got), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("item %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
