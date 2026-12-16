package apkver

import "testing"

func TestCompare(t *testing.T) {
	// Each pair is older, newer.
	for _, c := range [][2]string{
		{"5.1.2", "5.1.2_git7"},
		{"5.1.2_git7", "5.1.3"},
		{"5.1.3", "5.1.3_git0"},
		{"5.1.2_git9", "5.1.2_git10"},
		{"0.0.0_git20261215143000", "0.0.0_git20261216000000"},
		{"1.2", "1.2.1"},
		{"1.2_rc1", "1.2"},
		{"1.2_alpha", "1.2_beta"},
		{"1.2", "1.2_p1"},
		{"1.2a", "1.2b"},
		{"1.2", "1.2a"},
		{"1.9", "1.10"},
		{"1.0-r1", "1.0-r2"},
		{"1.0-r9", "1.0-r10"},
		{"5.1.2_git7-r0", "5.1.2_git8-r0"},
		{"1.0_git1-r5", "1.0_git2-r0"},
	} {
		if got := Compare(c[0], c[1]); got != -1 {
			t.Errorf("Compare(%q, %q) = %d, want -1", c[0], c[1], got)
		}
		if got := Compare(c[1], c[0]); got != 1 {
			t.Errorf("Compare(%q, %q) = %d, want 1", c[1], c[0], got)
		}
	}
	for _, v := range []string{"1.0", "1.0_git3-r2", "01.0"} {
		if got := Compare(v, v); got != 0 {
			t.Errorf("Compare(%q, %q) = %d", v, v, got)
		}
	}
	if Compare("01.0", "1.0") != 0 {
		t.Error("leading zeros should not matter")
	}
}
