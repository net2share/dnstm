package updater

import (
	"errors"
	"testing"

	"github.com/net2share/go-corelib/binman"
)

func TestCheckForUpdatesMajor(t *testing.T) {
	tests := []struct {
		name, current, ofMajor, newest string
		err                            error
		update, newMajor               string
	}{
		{name: "same major", current: "v0.8.0", ofMajor: "v0.9.0", newest: "v0.9.0", update: "v0.9.0"},
		{name: "new major and an update", current: "v0.8.0", ofMajor: "v0.8.1", newest: "v1.0.0", update: "v0.8.1", newMajor: "v1.0.0"},
		{name: "new major only", current: "v0.8.0", ofMajor: "v0.8.0", newest: "v1.2.3", newMajor: "v1.2.3"},
		{name: "none of this major", current: "v0.8.0", newest: "v1.0.0", newMajor: "v1.0.0"},
		{name: "development build", current: "dev", ofMajor: "v0.8.1", newest: "v1.0.0", update: "v0.8.1", newMajor: "v1.0.0"},
		{name: "no releases", current: "v0.8.0", err: errors.New("")},
		{name: "check fails", current: "v0.8.0", err: errors.New("x")},
	}
	defer func(old func(string, int) (*binman.GitHubRelease, *binman.GitHubRelease, error)) { getReleases = old }(getReleases)
	release := func(tag string) *binman.GitHubRelease {
		if tag == "" {
			return nil
		}
		return &binman.GitHubRelease{TagName: tag}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getReleases = func(_ string, major int) (*binman.GitHubRelease, *binman.GitHubRelease, error) {
				if major != 0 {
					t.Errorf("asked for major %d", major)
				}
				if tt.name == "no releases" {
					return nil, nil, nil
				}
				return release(tt.ofMajor), release(tt.newest), tt.err
			}
			report, err := CheckForUpdates(tt.current, UpdateOptions{SelfOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			update := ""
			if report.DnstmUpdate != nil {
				update = report.DnstmUpdate.Latest
			}
			if update != tt.update || report.NewMajor != tt.newMajor || (len(report.Warnings) > 0) != (tt.err != nil) {
				t.Errorf("update %q, new major %q, warnings %q", update, report.NewMajor, report.Warnings)
			}
			if (report.Notice() != "") != (tt.newMajor != "") {
				t.Errorf("notice %q", report.Notice())
			}
		})
	}
}
