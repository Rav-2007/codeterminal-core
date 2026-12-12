package report

import "testing"

func TestByRegion(t *testing.T) {
	preamble := []Row{{Product: "Monthly sales"}, {Product: "March"}}
	got := ByRegion(preamble, []Row{{"north", "pens", 4}, {"north", "ink", 2}})
	want := []string{"Monthly sales", "March", "ink", "pens"}
	if len(got["north"]) != len(want) {
		t.Fatalf("north = %v", got["north"])
	}
	for i, w := range want {
		if got["north"][i].Product != w {
			t.Errorf("north[%d] = %v, want %s", i, got["north"][i], w)
		}
	}
	if r := Regions(got); len(r) != 1 || r[0] != "north" {
		t.Errorf("Regions = %v", r)
	}
}
