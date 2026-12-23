package menu

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/updater"
)

func TestFormatUpdateBanner(t *testing.T) {
	update := &updater.VersionInfo{Current: "v0.8.0", Latest: "v0.8.1"}
	tests := []struct {
		name   string
		report *updater.UpdateReport
		want   []string // one per line, as a part of it
	}{
		{"no report", nil, nil},
		{"nothing", &updater.UpdateReport{}, nil},
		{"update", &updater.UpdateReport{DnstmUpdate: update}, []string{"dnstm v0.8.0 -> v0.8.1"}},
		{"new major", &updater.UpdateReport{NewMajor: "v1.0.0"}, []string{"v1.0.0, a new major version"}},
		{"both", &updater.UpdateReport{DnstmUpdate: update, NewMajor: "v1.0.0"}, []string{"dnstm v0.8.0 -> v0.8.1", "v1.0.0, a new major version"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatUpdateBanner(tt.report)
			var lines []string
			if got != "" {
				lines = strings.Split(got, "\n")
			}
			if len(lines) != len(tt.want) {
				t.Fatalf("got %q", got)
			}
			for i, want := range tt.want {
				if !strings.Contains(lines[i], want) {
					t.Errorf("line %d is %q, want %q in it", i, lines[i], want)
				}
			}
		})
	}
}
