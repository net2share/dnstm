package handlers

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

// recorder is an output that remembers what it was asked to show.
type recorder struct {
	actions.OutputWriter
	calls []string
}

func (r *recorder) BeginProgress(string)  { r.calls = append(r.calls, "begin") }
func (r *recorder) EndProgress()          { r.calls = append(r.calls, "end") }
func (r *recorder) Error(m string)        { r.calls = append(r.calls, "error: "+m) }
func (r *recorder) Success(m string)      { r.calls = append(r.calls, "success: "+m) }
func (r *recorder) Info(m string)         { r.calls = append(r.calls, "info: "+m) }
func (r *recorder) Warning(m string)      { r.calls = append(r.calls, "warning: "+m) }
func (r *recorder) Status(string)         {}
func (r *recorder) Step(int, int, string) {}
func (r *recorder) Separator(int)         {}
func (r *recorder) Println(a ...any)      { r.calls = append(r.calls, fmt.Sprint(a...)) }
func (r *recorder) Printf(format string, a ...any) {
	r.calls = append(r.calls, fmt.Sprintf(format, a...))
}

// The menu shows one result in one progress view. The command line gets the
// error, and no view. A proxy of the user's own, so no service is touched.
func TestApplyLogin(t *testing.T) {
	defer func(f func(*config.Config) error) { saveConfig = f }(saveConfig)
	const enabled, note = "success: SOCKS5 authentication enabled (user: me)", "info: dnstm only puts this login into shared URLs. The proxy at 127.0.0.1:1 must accept it too."
	for name, tt := range map[string]struct {
		menu, saved, off bool
		want             []string
	}{
		"menu":                {true, true, false, []string{"begin", enabled, note, "end"}},
		"menu, turned off":    {true, true, true, []string{"begin", "success: SOCKS5 authentication disabled", "end"}},
		"menu, not saved":     {true, false, false, []string{"begin", "error: Failed: failed to save config: disk full", "end"}},
		"command, saved":      {false, true, false, []string{enabled}},
		"command, turned off": {false, true, true, []string{"success: SOCKS5 authentication disabled"}},
		"command, not saved":  {false, false, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			saveConfig = func(*config.Config) error {
				if tt.saved {
					return nil
				}
				return errors.New("disk full")
			}
			cfg := &config.Config{Backends: []config.BackendConfig{{Tag: "own", Type: config.BackendSOCKS, Address: "127.0.0.1:1", Socks: &config.SocksConfig{User: "me", Password: "secret"}}}}
			if tt.off {
				cfg.Backends[0].Socks = nil
			}
			out := &recorder{}
			err := applyLogin(&actions.Context{Output: out, IsInteractive: tt.menu}, cfg, &cfg.Backends[0])
			if (err != nil) != (!tt.menu && !tt.saved) {
				t.Errorf("error %v", err)
			}
			if !slices.Equal(out.calls, tt.want) {
				t.Errorf("got  %q\nwant %q", out.calls, tt.want)
			}
		})
	}
}

func TestNewLoginNote(t *testing.T) {
	socks := config.BackendConfig{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS}
	for backend, want := range map[string]string{config.BuiltinSocksTag: "Clients of the tunnels on this backend", "shad": ""} {
		cfg := &config.Config{Backends: []config.BackendConfig{socks}, Tunnels: []config.TunnelConfig{{Tag: "a", Backend: backend}}}
		if got := newLoginNote(cfg, &cfg.Backends[0]); (got == "") != (want == "") || !strings.HasPrefix(got, want) {
			t.Errorf("a tunnel on %s: %q", backend, got)
		}
	}
}

// The command line says who gets in without the login of the built-in proxy.
// The menu has said it before, in its question.
func TestLoginOffWarning(t *testing.T) {
	defer func(f func(*config.Config) error) { saveConfig = f }(saveConfig)
	saveConfig = func(*config.Config) error { return nil }
	t.Setenv("PATH", t.TempDir()) // no systemctl: the proxy does not run

	const everyone = "warning: Everyone who can use a tunnel to this backend now gets in without a user and password."
	const domain = " With Slipstream, knowing the domain is enough."
	for name, tt := range map[string]struct {
		menu      bool
		backend   string
		transport config.TransportType
		want      string
	}{
		"command":                    {false, config.BuiltinSocksTag, config.TransportVayDNS, everyone},
		"command, Slipstream":        {false, config.BuiltinSocksTag, config.TransportSlipstream, everyone + domain},
		"command, Slipstream to own": {false, "own", config.TransportSlipstream, everyone},
		"menu, Slipstream":           {true, config.BuiltinSocksTag, config.TransportSlipstream, ""},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{
				Backends: []config.BackendConfig{{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:1"}},
				Tunnels:  []config.TunnelConfig{{Tag: "a", Backend: tt.backend, Transport: tt.transport}},
			}
			out := &recorder{}
			if err := applyLogin(&actions.Context{Output: out, IsInteractive: tt.menu}, cfg, &cfg.Backends[0]); err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, c := range out.calls {
				if strings.HasPrefix(c, "warning: ") {
					got += c
				}
			}
			if got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}
