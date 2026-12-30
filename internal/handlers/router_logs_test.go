package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

func TestRouterLogs(t *testing.T) {
	defer func(old func(int, ...string) (string, error)) { serviceLogs = old }(serviceLogs)
	for name, tt := range map[string]struct {
		menu  bool
		route config.RouteConfig
		want  string // whose log is shown
		title string
	}{
		"menu, multi":                  {true, config.RouteConfig{Mode: "multi", Default: "a"}, "dnstm-dnsrouter", "Logs: DNS router"},
		"menu, single":                 {true, config.RouteConfig{Mode: "single", Active: "a"}, "dnstm-a", "Logs: a"},
		"menu, single, none active":    {true, config.RouteConfig{Mode: "single"}, "", ""},
		"command, multi":               {false, config.RouteConfig{Mode: "multi", Default: "a"}, "dnstm-dnsrouter", ""},
		"command, single":              {false, config.RouteConfig{Mode: "single", Active: "a"}, "dnstm-a", ""},
		"command, single, none active": {false, config.RouteConfig{Mode: "single"}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			shown, lines := "", 0
			serviceLogs = func(n int, services ...string) (string, error) {
				shown, lines = strings.Join(services, " "), n
				return "", nil
			}
			out := &quietOutput{}
			ctx := &actions.Context{IsInteractive: tt.menu, Output: out, Values: map[string]any{"lines": 20},
				Config: &config.Config{Route: tt.route}}
			err := HandleRouterLogs(ctx)
			if shown != tt.want || (err != nil) != (tt.want == "") || tt.want != "" && lines != 20 || out.title != tt.title {
				t.Errorf("showed %q, titled %q, %d lines, %v, want %q", shown, out.title, lines, err, tt.want)
			}
		})
	}
}

type quietOutput struct {
	actions.OutputWriter
	title string
}

func (o *quietOutput) BeginProgress(title string) { o.title = title }
func (*quietOutput) Println(...any)               {}
func (*quietOutput) EndProgress()                 {}
