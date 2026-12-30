package handlers

import (
	"errors"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

func TestRouterLogs(t *testing.T) {
	defer func(old func(int, bool, ...string) (string, error)) { serviceLogs = old }(serviceLogs)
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
			shown, lines, host := "", 0, false
			serviceLogs = func(n int, hostname bool, services ...string) (string, error) {
				shown, lines, host = strings.Join(services, " "), n, hostname
				return "", nil
			}
			out := &quietOutput{}
			ctx := &actions.Context{IsInteractive: tt.menu, Output: out, Values: map[string]any{"lines": 20},
				Config: &config.Config{Route: tt.route}}
			err := HandleRouterLogs(ctx)
			if shown != tt.want || (err != nil) != (tt.want == "") || tt.want != "" && lines != 20 || out.title != tt.title {
				t.Errorf("showed %q, titled %q, %d lines, %v, want %q", shown, out.title, lines, err, tt.want)
			}
			if tt.want != "" && host == tt.menu {
				t.Errorf("with this server's name: %v", host)
			}
		})
	}
}

// Without a config that can be read, nobody knows whose log to show.
func TestRouterLogsBrokenConfig(t *testing.T) {
	defer func(logs func(int, bool, ...string) (string, error), load func() (*config.Config, error)) {
		serviceLogs, loadConfig = logs, load
	}(serviceLogs, loadConfig)
	shown := ""
	serviceLogs = func(_ int, _ bool, services ...string) (string, error) {
		shown = strings.Join(services, " ")
		return "", nil
	}
	loadConfig = func() (*config.Config, error) { return nil, errors.New("failed to parse config") }
	out := &quietOutput{}
	err := HandleRouterLogs(&actions.Context{Output: out})
	if err != nil || shown != "dnstm-dnsrouter" || !strings.Contains(out.warning, "failed to parse config") || !strings.Contains(out.warning, "journalctl -u dnstm-<tag>") {
		t.Errorf("showed %q, warned %q, %v", shown, out.warning, err)
	}
}

type quietOutput struct {
	actions.OutputWriter
	title, warning string
}

func (o *quietOutput) BeginProgress(title string) { o.title = title }
func (o *quietOutput) Warning(msg string)         { o.warning = msg }
func (*quietOutput) Println(...any)               {}
func (*quietOutput) EndProgress()                 {}
