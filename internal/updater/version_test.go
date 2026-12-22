package updater

import (
	"testing"
)

func TestIsNewer(t *testing.T) {
	tests := []struct {
		current string
		new     string
		want    bool
	}{
		{"v1.0.0", "v1.0.1", true},
		{"v1.0.1", "v1.0.0", false},
		{"v1.0.0", "v1.0.0", false},
		{"", "v1.0.0", true},
		{"dev", "v0.6.2", true},
		{"dev", "v0.0.1", true},
		{"v2025.01.01", "v2026.01.29", true},
		// make build versions (git describe --tags --always --dirty)
		{"v0.7.1-3-gabcdef0", "v0.7.1", false},
		{"v0.7.1-3-gabcdef0-dirty", "v0.7.1", false},
		{"v0.7.0-3-gabcdef0", "v0.7.1", true},
		{"1a2b3c4", "v0.7.1", true}, // a clone with no tags: a dev build
		{"v0.8.0-rc.1", "v0.8.0", true},
		{"v1.20260501.0", "v1.20260501.0", false},
	}

	for _, tt := range tests {
		t.Run(tt.current+"_"+tt.new, func(t *testing.T) {
			got := IsNewer(tt.current, tt.new)
			if got != tt.want {
				t.Errorf("IsNewer(%q, %q) = %v, want %v", tt.current, tt.new, got, tt.want)
			}
		})
	}
}
