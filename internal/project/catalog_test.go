package project

import "testing"

func TestAddToCatalog_CountsOnlyCatalogEntries(t *testing.T) {
	const existing = "- [Hand-edited label](projects/invoicing/review.md)\n"
	const generated = "- [invoicing](projects/invoicing/review.md)\n"
	for _, tc := range []struct {
		name   string
		before string
		body   string
		after  string
		listed bool
	}{
		{name: "below catalog", after: existing},
		{name: "inline prose", body: "See [the proposed review](projects/invoicing/review.md).\n"},
		{name: "fenced example", body: "```markdown\n" + existing + "```\n"},
		{name: "fenced catalog example", before: "~~~markdown\n" + catalogStart + "\n" + existing + catalogEnd + "\n~~~\n"},
		{name: "existing entry", body: existing, listed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.before + catalogStart + "\n" + tc.body + catalogEnd + "\n" + tc.after
			want := data
			if !tc.listed {
				want = tc.before + catalogStart + "\n" + tc.body + generated + catalogEnd + "\n" + tc.after
			}
			got, err := addToCatalog(data, "invoicing")
			if err != nil || got != want {
				t.Fatalf("catalog = %q, %v; want %q", got, err, want)
			}
		})
	}
}
