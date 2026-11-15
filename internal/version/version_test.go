package version

import "testing"

func TestParse(t *testing.T) {
	good := map[string]Number{
		"v1.0.7":   {1, 0, 7},
		"1.0.7":    {1, 0, 7},
		"v0.0.0":   {0, 0, 0},
		"v12.34.5": {12, 34, 5},
		"v1.0.07":  {1, 0, 7},
	}
	for in, want := range good {
		got, ok := Parse(in)
		if !ok || got != want {
			t.Errorf("Parse(%q) = %v, %v; want %v, true", in, got, ok, want)
		}
	}

	bad := []string{
		"", "dev", "v", "v1", "v1.0", "v1.0.7.1", "v1.0.x", "v1..7", "v1.0.7-rc1",
		"v1.0.7+build", "V1.0.7", "vv1.0.7", "v+1.0.7", "v-1.0.7", "v1.0.7 ", " v1.0.7",
		"v1.0.99999999999999999999", "latest", "v1.0.7/../..",
	}
	for _, in := range bad {
		if got, ok := Parse(in); ok {
			t.Errorf("Parse(%q) = %v, true; want it rejected", in, got)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.7", "v1.0.7", 0},
		{"v1.0.8", "v1.0.7", 1},
		{"v1.0.7", "v1.0.8", -1},
		// Numeric, not text: 10 is newer than 9.
		{"v1.0.10", "v1.0.9", 1},
		{"v1.10.0", "v1.9.9", 1},
		{"v2.0.0", "v1.99.99", 1},
		{"1.0.7", "v1.0.7", 0},
	}
	for _, c := range cases {
		a, okA := Parse(c.a)
		b, okB := Parse(c.b)
		if !okA || !okB {
			t.Fatalf("could not parse %q or %q", c.a, c.b)
		}
		if got := Compare(a, b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestStringAndIsRelease(t *testing.T) {
	if got := (Number{1, 0, 7}).String(); got != "v1.0.7" {
		t.Errorf("String() = %q", got)
	}

	old := Version
	t.Cleanup(func() { Version = old })

	Version = "dev"
	if IsRelease() {
		t.Error(`"dev" counted as a release`)
	}
	Version = "v1.0.7"
	if !IsRelease() {
		t.Error(`"v1.0.7" not counted as a release`)
	}
}
