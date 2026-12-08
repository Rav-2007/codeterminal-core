package invoice

import "testing"

func TestHiddenTotalsFollowTheFinancePolicy(t *testing.T) {
	for _, c := range []struct {
		lines []Line
		want  int64
	}{
		{[]Line{{1200, 1, 0}}, 1306},
		{[]Line{{1400, 2, 0}}, 3048},
		{[]Line{{400, 1, 0}}, 436},
		{[]Line{{333, 4, 0}}, 1450},
		{[]Line{{99, 1, 0}}, 108},
		{[]Line{{1001, 2, 10}}, 1962},
		{[]Line{{99, 4, 10}, {800, 4, 10}, {4999, 2, 33}}, 10819},
		{[]Line{{250, 4, 0}, {99, 6, 5}}, 1704},
		{[]Line{{57, 4, 10}, {250, 6, 5}, {250, 7, 0}}, 3680},
	} {
		if got := Total(c.lines); got != c.want {
			t.Errorf("Total(%v) = %d, want %d", c.lines, got, c.want)
		}
	}
}
