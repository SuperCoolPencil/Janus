package main

import "testing"

func TestIsNewerRelease(t *testing.T) {
	for _, test := range []struct {
		current, latest string
		want            bool
	}{
		{"v0.9.9", "v0.10.0", true},
		{"v1.0.0", "v0.99.0", false},
		{"v1.2.3", "v1.2.4", true},
		{"v1.2.3", "v1.2.3", false},
		{"v1.2.3", "v1.3.0-rc.1", false},
		{"dev", "v1.2.3", false},
	} {
		if got := isNewerRelease(test.current, test.latest); got != test.want {
			t.Errorf("isNewerRelease(%q, %q) = %t, want %t", test.current, test.latest, got, test.want)
		}
	}
}
