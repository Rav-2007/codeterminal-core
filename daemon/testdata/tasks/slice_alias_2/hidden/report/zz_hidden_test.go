package report

import "testing"

func TestZZHiddenEachRegionHasOnlyItsOwnRows(t *testing.T) {
	for run := 0; run < 50; run++ { // ByRegion visits regions in map order, which varies
		preamble := Preamble("March")
		rows := []Row{{"north", "pens", 4}, {"south", "ink", 9}, {"east", "lamps", 1}, {"north", "desks", 2}, {"south", "chairs", 3}, {"west", "paper", 7}}
		got := ByRegion(preamble, rows)
		want := map[string][]string{"north": {"desks", "pens"}, "south": {"chairs", "ink"}, "east": {"lamps"}, "west": {"paper"}}
		for region, products := range want {
			sec := got[region]
			if len(sec) != 2+len(products) || sec[0].Product != "Monthly sales" || sec[1].Product != "March" {
				t.Fatalf("run %d: %s's section = %v", run, region, sec)
			}
			for i, p := range products {
				if r := sec[2+i]; r.Region != region || r.Product != p {
					t.Fatalf("run %d: %s's row %d = %v, want %s", run, region, i, r, p)
				}
			}
		}
		if len(preamble) != 2 || preamble[1].Product != "March" {
			t.Fatalf("the preamble itself changed: %v", preamble)
		}
	}
}
