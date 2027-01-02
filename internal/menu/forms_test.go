package menu

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui/uitest"
)

var (
	accept   = uitest.Accept
	cancel   = uitest.Cancel
	choose   = uitest.Choose
	enter    = uitest.Type
	password = uitest.Password
)

func testContext(tag string) *actions.Context {
	return &actions.Context{IsInteractive: true, Values: map[string]any{"tag": tag}, Config: &config.Config{
		Backends: []config.BackendConfig{
			{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:1080", Socks: &config.SocksConfig{User: " now ", Password: "old"}},
			{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"},
			{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:80"},
			{Tag: "free", Type: config.BackendCustom, Address: "127.0.0.1:81"},
		},
		Tunnels: []config.TunnelConfig{
			{Tag: "over-ssh", Transport: config.TransportDNSTT, Backend: "ssh", Domain: "a.example.com"},
			{Tag: "over-web", Transport: config.TransportSlipstream, Backend: "web", Domain: "b.example.com"},
		},
	}}
}

// What each form asks for, and what the action gets.
func TestForms(t *testing.T) {
	for name, tt := range map[string]struct {
		action, tag string
		steps       []uitest.Step
		want        map[string]any
	}{
		"shadowsocks backend": {actions.ActionBackendAdd, "",
			[]uitest.Step{choose("Backend Type", "Shadowsocks"), enter("Tag", "shad"), password("Password", "secret"), choose("Encryption Method", "AES-128-GCM")},
			map[string]any{"type": "shadowsocks", "tag": "shad", "password": "secret", "method": "aes-128-gcm"}},
		"shadowsocks backend with defaults": {actions.ActionBackendAdd, "",
			[]uitest.Step{choose("Backend Type", "Shadowsocks"), enter("Tag", "shad"), password("Password", ""), choose("Encryption Method", "Skip")},
			map[string]any{"type": "shadowsocks", "tag": "shad", "password": ""}},
		"custom backend": {actions.ActionBackendAdd, "",
			[]uitest.Step{choose("Backend Type", "Custom"), enter("Tag", "ab"), enter("Tag", "WEB").Shows("at least 3").Has("ab"), enter("Tag", "web2").Shows("backend 'web' already exists"),
				enter("Address", ""), enter("Address", "127.0.0.1").Shows("Address is required"), enter("Address", "127.0.0.1:0").Shows("a host and a port").Has("127.0.0.1"), enter("Address", " 127.0.0.1:8080 ").Shows("between 1 and 65535")},
			map[string]any{"type": "custom", "tag": "web2", "address": "127.0.0.1:8080"}},
		"socks login": {actions.ActionBackendAuth, "socks",
			[]uitest.Step{enter("Username", strings.Repeat("x", 256)).Has(" now "), enter("Username", "").Shows("at most 255"), password("Password", ""), password("Password", " secret ").Shows("password is required")},
			map[string]any{"tag": "socks", "user": " now ", "password": " secret "}},
		"log": {actions.ActionTunnelLogs, "over-web",
			[]uitest.Step{enter("Number of lines", "3 000"), enter("Number of lines", "-5").Shows("whole number").Has("3 000"), enter("Number of lines", "3000").Shows("whole number")},
			map[string]any{"tag": "over-web", "lines": 3000}},
		"share over ssh": {actions.ActionTunnelShare, "over-ssh",
			[]uitest.Step{enter("SSH User", ""), enter("SSH User", "nobody-here").Shows("SSH user is required"), enter("SSH User", "root").Shows("there is no user").Has("nobody-here"), password("Password", "").Shows("leave empty to use a key"),
				enter("SSH Private Key", ""), enter("SSH Private Key", "nokey").Shows("a key is needed"), enter("SSH Private Key", ".").Shows("cannot read the file nokey"), enter("SSH Private Key", "forms_test.go").Shows("is a directory")},
			map[string]any{"tag": "over-ssh", "user": "root", "password": "", "key": "forms_test.go"}},
		"share over ssh, password only": {actions.ActionTunnelShare, "over-ssh",
			[]uitest.Step{enter("SSH User", "root"), password("Password", "secret"), enter("SSH Private Key", "")},
			map[string]any{"tag": "over-ssh", "user": "root", "password": "secret", "key": ""}},
		"share": {actions.ActionTunnelShare, "over-web", nil, map[string]any{"tag": "over-web"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := transport.BackendAvailable(config.BackendShadowsocks); err != nil && tt.want["type"] == "shadowsocks" {
				t.Skip(err)
			}
			ctx := testContext(tt.tag)
			uitest.Answer(t, tt.steps...)
			if err := collectInputs(ctx, actions.Get(tt.action)); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(ctx.Values, tt.want) {
				t.Errorf("got %v, want %v", ctx.Values, tt.want)
			}
		})
	}
}

// Esc at any question cancels the whole form.
func TestFormsCancel(t *testing.T) {
	const add, auth, share = actions.ActionBackendAdd, actions.ActionBackendAuth, actions.ActionTunnelShare
	ss := choose("Backend Type", "Shadowsocks")
	custom := choose("Backend Type", "Custom")
	for _, tt := range []struct {
		action, tag string
		steps       []uitest.Step
	}{
		{add, "", []uitest.Step{cancel("Backend Type")}},
		{add, "", []uitest.Step{custom, cancel("Tag")}},
		{add, "", []uitest.Step{custom, accept("Tag"), cancel("Address")}},
		{add, "ss", []uitest.Step{ss, accept("Tag"), cancel("Password")}},
		{add, "ss", []uitest.Step{ss, accept("Tag"), accept("Password"), cancel("Encryption Method")}},
		{auth, "socks", []uitest.Step{cancel("Username")}},
		{auth, "socks", []uitest.Step{enter("Username", "me"), cancel("Password")}},
		{share, "over-ssh", []uitest.Step{cancel("SSH User")}},
		{share, "over-ssh", []uitest.Step{enter("SSH User", "root"), cancel("Password")}},
		{share, "over-ssh", []uitest.Step{enter("SSH User", "root"), accept("Password"), cancel("SSH Private Key")}},
	} {
		t.Run(fmt.Sprintf("%s after %d", tt.action, len(tt.steps)-1), func(t *testing.T) {
			if err := transport.BackendAvailable(config.BackendShadowsocks); err != nil && tt.tag == "ss" {
				t.Skip(err)
			}
			uitest.Answer(t, tt.steps...)
			if err := collectInputs(testContext(tt.tag), actions.Get(tt.action)); err != errCancelled {
				t.Errorf("got %v", err)
			}
		})
	}
}

// An action runs only after its form and its confirmation.
func TestActionRunsOnlyWhenConfirmed(t *testing.T) {
	const id = "test.form"
	ran := 0
	actions.Register(&actions.Action{ID: id,
		Args:    &actions.ArgsSpec{Name: "tag", Required: true},
		Inputs:  []actions.InputField{{Name: "name", Label: "Name", Type: actions.InputTypeText}},
		Confirm: &actions.ConfirmConfig{Message: "Sure?", DefaultNo: true},
		Handler: func(ctx *actions.Context) error {
			if ran++; ctx.GetString("tag") != "a" || ctx.GetString("name") != "b" {
				t.Errorf("got %v", ctx.Values)
			}
			return nil
		}})
	direct := func() error { return RunAction(id) }
	withTag := func() error { return runActionWithArgs(id, []string{"a"}) }
	for name, tt := range map[string]struct {
		run   func() error
		steps []uitest.Step
		want  error
	}{
		"yes":                {direct, []uitest.Step{enter("tag", "a"), enter("Name", "b"), choose("Sure?", "Yes")}, nil},
		"no":                 {direct, []uitest.Step{enter("tag", "a"), enter("Name", "b"), choose("Sure?", "No")}, errCancelled},
		"esc in the tag":     {direct, []uitest.Step{cancel("tag")}, errCancelled},
		"esc in the form":    {direct, []uitest.Step{enter("tag", "a"), cancel("Name")}, errCancelled},
		"tag, yes":           {withTag, []uitest.Step{enter("Name", "b"), choose("Sure 'a'?", "Yes")}, nil},
		"tag, no":            {withTag, []uitest.Step{enter("Name", "b"), choose("Sure 'a'?", "No")}, errCancelled},
		"tag, esc in a form": {withTag, []uitest.Step{cancel("Name")}, errCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			ran = 0
			uitest.Answer(t, tt.steps...)
			if err := tt.run(); err != tt.want || (ran == 1) != (tt.want == nil) {
				t.Errorf("got %v, ran %d times", err, ran)
			}
		})
	}
}

func TestConfirmations(t *testing.T) {
	const tunnel, backend, uninstall, auth = actions.ActionTunnelRemove, actions.ActionBackendRemove, actions.ActionUninstall, actions.ActionBackendAuth
	for name, tt := range map[string]struct {
		action, tag string
		steps       []uitest.Step
		want        string // "" if the action may run
	}{
		"yes":                 {tunnel, "over-web", []uitest.Step{choose("Remove tunnel 'over-web'?", "Yes")}, ""},
		"no":                  {tunnel, "over-web", []uitest.Step{choose("Remove tunnel 'over-web'?", "No")}, errCancelled.Error()},
		"esc":                 {tunnel, "over-web", []uitest.Step{cancel("Remove tunnel 'over-web'?")}, errCancelled.Error()},
		"enter removes none":  {tunnel, "over-web", []uitest.Step{accept("Remove tunnel 'over-web'?").Shows("deletes the key")}, errCancelled.Error()},
		"backend not in use":  {backend, "free", []uitest.Step{choose("Remove backend 'free'?", "Yes")}, ""},
		"enter keeps backend": {backend, "free", []uitest.Step{accept("Remove backend 'free'?")}, errCancelled.Error()},
		"backend in use":      {backend, "web", nil, "in use"},
		"built-in backend":    {backend, "socks", nil, "built-in"},
		"enter keeps it all":  {uninstall, "", []uitest.Step{accept(actions.Get(uninstall).Confirm.Message).Shows("SSH tunnel users stay")}, errCancelled.Error()},
		"login changed":       {auth, "ssh", nil, ""},
		"no confirmation set": {actions.ActionTunnelStop, "over-web", nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			uitest.Answer(t, tt.steps...)
			err := handleConfirmation(testContext(tt.tag), actions.Get(tt.action), tt.tag)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			if tt.want == errCancelled.Error() && !errors.Is(err, errCancelled) {
				t.Errorf("got %v, want it cancelled", err)
			}
		})
	}
}

// Enter twice on the way to the mode must not switch it, and a switch says
// which tunnels it stops or starts.
func TestModeQuestion(t *testing.T) {
	const page, toSingle, toMulti = "Operating Mode", "Switch to single mode?", "Switch to multi mode?"
	for name, tt := range map[string]struct {
		mode  string
		steps []uitest.Step
		want  error
	}{
		"multi, enter":       {"multi", []uitest.Step{accept(page).Offers("Single-tunnel", "Multi-tunnel (current)")}, nil},
		"multi, single":      {"multi", []uitest.Step{choose(page, "Single"), accept(toSingle).Shows("Only 'over-web' will run", "All other tunnels stop")}, errCancelled},
		"multi, single, yes": {"multi", []uitest.Step{choose(page, "Single"), choose(toSingle, "Yes")}, nil},
		"single, enter":      {"single", []uitest.Step{accept(page).Offers("Single-tunnel (current)", "Multi-tunnel")}, nil},
		"single, multi":      {"single", []uitest.Step{choose(page, "Multi"), accept(toMulti).Shows("Every tunnel starts", "Tunnels 'over-ssh' and 'over-web' are both below example.com")}, errCancelled},
		"single, multi, yes": {"single", []uitest.Step{choose(page, "Multi"), choose(toMulti, "Yes")}, nil},
		"nothing to disturb": {"none yet", []uitest.Step{choose(page, "Multi")}, nil},
		"one tunnel":         {"one tunnel", []uitest.Step{choose(page, "Single")}, nil},
		"active one is gone": {"multi", []uitest.Step{choose(page, "Single"), accept(toSingle).Shows("Only 'over-ssh' will run")}, errCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := testContext("")
			ctx.Config.Route = config.RouteConfig{Mode: tt.mode, Active: "over-web"}
			if name == "active one is gone" {
				ctx.Config.Route.Active = "gone"
			}
			if tt.mode == "one tunnel" {
				ctx.Config.Tunnels = ctx.Config.Tunnels[:1]
			}
			if tt.mode == "none yet" {
				ctx.Config.Tunnels = nil
			}
			uitest.Answer(t, tt.steps...)
			action := actions.Get(actions.ActionRouterMode)
			if err := collectInputs(ctx, action); err != nil {
				t.Fatal(err)
			}
			if err := handleConfirmation(ctx, action, ""); err != tt.want {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
}

// A switch to multi mode that cannot work is refused before the question.
func TestModeSharedDomain(t *testing.T) {
	ctx := testContext("")
	ctx.Config.Route = config.RouteConfig{Mode: "single", Active: "over-web"}
	ctx.Config.Tunnels[0].Domain = "B.example.com"
	uitest.Answer(t, choose("Operating Mode", "Multi"))
	action := actions.Get(actions.ActionRouterMode)
	if err := collectInputs(ctx, action); err != nil {
		t.Fatal(err)
	}
	if err := handleConfirmation(ctx, action, ""); err == nil || !strings.Contains(err.Error(), "'over-ssh' and 'over-web' share the same domain") {
		t.Errorf("got %v", err)
	}
}

// Turning off the login asks first, and No leaves it on.
func TestLoginOffQuestion(t *testing.T) {
	action := actions.Get(actions.ActionBackendAuth)
	old := *action
	defer func() { *action = old }()
	ran := false
	action.Exclusive, action.Handler = false, func(ctx *actions.Context) error {
		ran = ctx.GetBool("disable")
		return nil
	}
	login := &config.SocksConfig{User: "me", Password: "secret"}
	page := choose("Authentication", "Disable")
	for name, tt := range map[string]struct {
		tag   string
		steps []uitest.Step
		want  error
	}{
		"enter":     {"socks", []uitest.Step{page, accept("Turn off authentication for 'socks'?").Shows("gets in without them")}, errCancelled},
		"yes":       {"socks", []uitest.Step{page, choose("Turn off authentication for 'socks'?", "Yes")}, nil},
		"own proxy": {"mine", []uitest.Step{page, choose("Turn off authentication for 'mine'?", "Yes").Shows("The proxy itself does not change")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			ran = false
			uitest.Answer(t, tt.steps...)
			err := runBackendAuthMenu(tt.tag, &config.BackendConfig{Tag: tt.tag, Type: config.BackendSOCKS, Socks: login})
			if err != tt.want || ran != (tt.want == nil) {
				t.Errorf("got %v, ran %v", err, ran)
			}
		})
	}
}

// Another session changes the config between the question and the answer.
func TestQuestionOutdated(t *testing.T) {
	route := func(mode, active string, tunnels int) *config.Config {
		c := testContext("").Config
		c.Route, c.Tunnels = config.RouteConfig{Mode: mode, Active: active}, c.Tunnels[:tunnels]
		return c
	}
	for name, tt := range map[string]struct {
		choice        string
		before, after *config.Config
		ok            bool
	}{
		"nothing changed":              {"single", route("multi", "over-web", 2), route("multi", "over-web", 2), true},
		"another tunnel is kept":       {"single", route("multi", "over-web", 2), route("multi", "over-ssh", 2), false},
		"the mode was the current one": {"single", route("single", "over-web", 2), route("multi", "over-web", 2), false},
		"there is a second tunnel now": {"single", route("multi", "over-ssh", 1), route("multi", "over-ssh", 2), false},
		"already switched":             {"single", route("multi", "over-web", 2), route("single", "over-web", 2), true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := &actions.Context{Config: tt.before, Values: map[string]any{"mode": tt.choice}}
			if err := refresh(actions.Get(actions.ActionRouterMode), ctx, tt.after); (err == nil) != tt.ok {
				t.Errorf("got %v", err)
			}
			if ctx.Config.Route != tt.after.Route {
				t.Error("the action does not get the new config")
			}
		})
	}
}

// Stop asks first, and Enter stops nothing.
func TestStopQuestion(t *testing.T) {
	const title = "Stop the router?"
	for name, tt := range map[string]struct {
		route   config.RouteConfig
		tunnels int
		steps   []uitest.Step
		want    error
	}{
		"multi, enter":        {config.RouteConfig{Mode: "multi"}, 2, []uitest.Step{accept(title).Shows("Every tunnel stops and stays off", "after a reboot", "you lose this connection")}, errCancelled},
		"multi, yes":          {config.RouteConfig{Mode: "multi"}, 2, []uitest.Step{choose(title, "Yes")}, nil},
		"single, enter":       {config.RouteConfig{Mode: "single", Active: "over-web"}, 2, []uitest.Step{accept(title).Shows("'over-web' stops")}, errCancelled},
		"single, none active": {config.RouteConfig{Mode: "single"}, 2, nil, nil},
		"no tunnels":          {config.RouteConfig{Mode: "multi"}, 0, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := testContext("")
			ctx.Config.Route, ctx.Config.Tunnels = tt.route, ctx.Config.Tunnels[:tt.tunnels]
			uitest.Answer(t, tt.steps...)
			if err := handleConfirmation(ctx, actions.Get(actions.ActionRouterStop), ""); err != tt.want {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
}
