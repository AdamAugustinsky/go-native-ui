package install

import "testing"

// The downgrade guard reads versions number by number: a download never
// replaces a newer install, and what does not read as a version counts as
// older (it is replaced).
func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"0.6.35", "0.7.1", -1, true},
		{"0.7.10", "0.7.9", 1, true},
		{"0.7.1.0", "0.7.1", 0, true},
		{"1.0", "0.99.99", 1, true},
		{"0.7.1-rc.2", "0.7.1", 0, true},
		{" 0.7.1\r\n", "0.7.1", 0, true},
		{"99.0.0", "0.7.18", 1, true},
		{"", "0.7.1", 0, false},
		{"0.7.x", "0.7.1", 0, false},
		{"v0.7.1", "0.7.1", 0, false},
		{"0.7.1", "", 0, false},
	} {
		if got, ok := compareVersions(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("compareVersions(%q, %q) = %d, %v; want %d, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}
