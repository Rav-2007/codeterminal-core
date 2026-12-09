package export

import "testing"

func TestByCustomer(t *testing.T) {
	header := []Line{{Text: "Shop"}, {Text: "Statement for March"}}
	got := ByCustomer(header, []Line{{"ada", "Notebook", 450}})
	if len(got["ada"]) != 3 || got["ada"][2].Text != "Notebook" {
		t.Fatalf("ada's statement = %v", got["ada"])
	}
}

func TestHeader(t *testing.T) {
	if h := Header("Shop", "March"); len(h) != 2 || h[1].Text != "Statement for March" {
		t.Fatalf("Header = %v", h)
	}
}
