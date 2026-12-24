package version

import "testing"

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.0", "0.2.1", -1},
		{"0.10.0", "0.2.0", 1},
		{"v1.2.3", "1.2.3", 0},
		{"0.2.0-rc.1", "0.2.0", -1},
		{"0.2.0", "0.2.0-alpha.1", 1},
		{"0.2.0-alpha.1", "0.2.0-beta.1", -1},
		{"0.2.0+build.1", "0.2.0+build.2", 0},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
