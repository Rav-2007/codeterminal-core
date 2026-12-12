// Package report is the monthly sales report, one section per region.
package report

import "sort"

// Row is one row of the report.
type Row struct {
	Region  string
	Product string
	Units   int
}

// Preamble is the rows at the top of every region's section.
func Preamble(month string) []Row {
	p := make([]Row, 0, 6)
	p = append(p, Row{Product: "Monthly sales"})
	p = append(p, Row{Product: month})
	return p
}

// ByRegion is each region's section: the preamble, then the region's rows
// sorted by product.
func ByRegion(preamble []Row, rows []Row) map[string][]Row {
	groups := map[string][]Row{}
	for _, r := range rows {
		groups[r.Region] = append(groups[r.Region], r)
	}
	out := map[string][]Row{}
	for region, rs := range groups {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Product < rs[j].Product })
		out[region] = append(append([]Row(nil), preamble...), rs...) // a copy: appending to preamble itself would write into another region
	}
	return out
}

// Regions is the regions in the report, sorted.
func Regions(sections map[string][]Row) []string {
	names := make([]string, 0, len(sections))
	for r := range sections {
		names = append(names, r)
	}
	sort.Strings(names)
	return names
}
