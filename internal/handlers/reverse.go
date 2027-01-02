package handlers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/ui"
)

func init() {
	actions.SetReverseHandler(actions.ActionReverseList, HandleReverseList)
	actions.SetReverseHandler(actions.ActionReverseStatus, HandleReverseStatus)
	actions.SetReverseHandler(actions.ActionReverseLogs, HandleReverseLogs)
	actions.SetReverseHandler(actions.ActionReverseStart, HandleReverseStart)
	actions.SetReverseHandler(actions.ActionReverseStop, HandleReverseStop)
	actions.SetReverseHandler(actions.ActionReverseRemove, HandleReverseRemove)
	actions.SetReverseHandler(actions.ActionReverseShare, HandleReverseShare)
}

// ReverseTunnel is a reverse tunnel on this server, on either side, with its
// state.
type ReverseTunnel struct {
	Tag     string
	Domains []string
	// Stray means that it is not in the config: only its service is left.
	Stray bool
	// Reverse has the proxy for this server's programs. Only the inside has
	// one.
	Reverse *config.ReverseConfig
	// Exit is set on the outside.
	Exit *config.ExitConfig
	// Units are its services: on the inside, also the tunnel's own.
	Units []ReverseUnit
	// State is what its service says, or nil.
	State *reversesvc.State
}

// ReverseUnit is a service of a reverse tunnel.
type ReverseUnit struct {
	Name  string
	State service.State
}

// readReverseState is a seam for tests.
var readReverseState = reversesvc.ReadState

// ReverseTunnels returns the reverse tunnels of this server.
func ReverseTunnels(cfg *config.Config) []ReverseTunnel {
	var list []ReverseTunnel
	for i := range cfg.Tunnels {
		if t := &cfg.Tunnels[i]; cfg.IsReverse(t) {
			list = append(list, ReverseTunnel{Tag: t.Tag, Domains: t.AllDomains(), Reverse: cfg.GetBackendByTag(t.Backend).Reverse,
				Units: []ReverseUnit{{Name: router.GetServiceName(t.Tag)}, {Name: reversesvc.ServiceName(t.Tag)}}})
		}
	}
	for i := range cfg.Exits {
		e := &cfg.Exits[i]
		list = append(list, ReverseTunnel{Tag: e.Tag, Domains: e.AllDomains(), Exit: e, Units: []ReverseUnit{{Name: reversesvc.ServiceName(e.Tag)}}})
	}
	for _, tag := range reversesvc.Strays(cfg) {
		list = append(list, ReverseTunnel{Tag: tag, Domains: []string{"-"}, Stray: true, Units: []ReverseUnit{{Name: reversesvc.ServiceName(tag)}}})
	}
	var names []string
	for _, r := range list {
		for _, u := range r.Units {
			names = append(names, u.Name)
		}
	}
	states := serviceStates(names)
	for i := range list {
		r := &list[i]
		for j := range r.Units {
			r.Units[j].State = states[r.Units[j].Name]
		}
		if r.running() {
			r.State, _ = readReverseState(r.Tag)
		}
	}
	return list
}

// running reports whether all its services run. Without them, what State says
// does not count.
func (r *ReverseTunnel) running() bool {
	return !slices.ContainsFunc(r.Units, func(u ReverseUnit) bool { return !u.State.Active || u.State.Failing })
}

// startTime is how long a way out may need until its tunnel works.
const startTime = 10 * time.Second

// Status is the state in a few words.
func (r *ReverseTunnel) Status() string {
	stopped := !slices.ContainsFunc(r.Units, func(u ReverseUnit) bool { return u.State.Active || u.State.Failing })
	switch {
	case stopped:
		return "Stopped"
	case !r.running():
		return "Failing"
	case r.Stray:
		return "Running"
	case r.State == nil, r.State.First && r.Units[0].State.Age < startTime:
		return "Starting"
	case r.Exit != nil && r.State.Problem == "", r.Exit == nil && len(r.State.Servers) > 0:
		return "Connected"
	}
	return "Not connected"
}

// Symbol returns the symbol for the state.
func (r *ReverseTunnel) Symbol() string {
	switch r.Status() {
	case "Connected", "Running":
		return actions.SymbolRunning
	case "Stopped", "Starting":
		return actions.SymbolStopped
	}
	return actions.SymbolError
}

// Side says what this server is in the reverse tunnel.
func (r *ReverseTunnel) Side() string {
	if r.Stray {
		return "not in the config"
	}
	if r.Exit != nil {
		return "is the way out"
	}
	return "is restricted"
}

// GetReverseTunnel returns the reverse tunnel tag, or nil.
func GetReverseTunnel(cfg *config.Config, tag string) *ReverseTunnel {
	list := ReverseTunnels(cfg)
	if i := slices.IndexFunc(list, func(r ReverseTunnel) bool { return r.Tag == tag }); i >= 0 {
		return &list[i]
	}
	return nil
}

// requireReverse returns the config and the tag that a command names, and on
// the outside the exit.
func requireReverse(ctx *actions.Context) (*config.Config, string, *config.ExitConfig, error) {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	tag, err := RequireTag(ctx, "reverse")
	if err != nil {
		return nil, "", nil, err
	}
	if slices.Contains(reversesvc.Strays(cfg), tag) {
		return nil, "", nil, actions.NewActionError(fmt.Sprintf("reverse tunnel '%s' is not in the config, only its service is left", tag),
			fmt.Sprintf("To remove it: 'dnstm reverse remove -t %s --force'", tag))
	}
	if !slices.Contains(cfg.ReverseTags(), tag) {
		return nil, "", nil, actions.ReverseNotFoundError(tag)
	}
	return cfg, tag, cfg.GetExitByTag(tag), nil
}

// HandleReverseList lists the reverse tunnels of both sides.
func HandleReverseList(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}
	list := ReverseTunnels(cfg)
	if len(list) == 0 {
		ctx.Output.Println("No reverse tunnels")
		return nil
	}
	ctx.Output.Println()
	ctx.Output.Printf("%-16s %-18s %-24s %s\n", "TAG", "THIS SERVER", "DOMAIN", "STATUS")
	ctx.Output.Separator(74)
	for _, r := range list {
		ctx.Output.Printf("%-16s %-18s %-24s %s\n", r.Tag, r.Side(), config.ShortDomains(r.Domains), r.Status())
	}
	ctx.Output.Println()
	return nil
}

// HandleReverseStatus shows a reverse tunnel.
func HandleReverseStatus(ctx *actions.Context) error {
	cfg, tag, _, err := requireReverse(ctx)
	if err != nil {
		return err
	}
	info := reverseInfo(cfg, GetReverseTunnel(cfg, tag))
	if ctx.IsInteractive {
		for _, s := range info.Sections {
			for i := range s.Rows {
				s.Rows[i].Value = ui.MenuText(s.Rows[i].Value)
			}
		}
		return ctx.Output.ShowInfo(info)
	}
	for _, s := range info.Sections {
		ctx.Output.Println()
		if s.Title != "" {
			ctx.Output.Println(s.Title + ":")
		}
		for _, row := range s.Rows {
			if row.Key == "" {
				ctx.Output.Println("  " + row.Value)
			} else {
				ctx.Output.Printf("%-13s %s\n", row.Key+":", row.Value)
			}
		}
	}
	ctx.Output.Println()
	return nil
}

func reverseInfo(cfg *config.Config, r *ReverseTunnel) actions.InfoConfig {
	main := actions.InfoSection{Rows: []actions.InfoRow{
		{Key: "This server", Value: r.Side()},
		domainsRow(r.Domains),
		{Key: "Status", Value: r.Status()},
	}}
	add := func(key, value string) { main.Rows = append(main.Rows, actions.InfoRow{Key: key, Value: value}) }
	if r.Exit == nil {
		add("Proxy", r.Reverse.ProxyURL())
	} else {
		if s := r.State; s != nil && s.Problem == "" {
			add("Since", localTime(s.Since))
			add("Number", reversesvc.Number(s.Number)+", in the other server's list")
		} else if s != nil && r.Status() != "Starting" {
			add("Problem", s.Problem)
			add("Since", localTime(s.Since))
		}
		add("Resolvers", strings.Join(r.Exit.ResolvedResolvers(), ", "))
		if r.State != nil && r.State.Hint != "" {
			add("Note", r.State.Hint)
		}
	}
	for _, u := range r.Units {
		add("Service", fmt.Sprintf("%s (%s)", u.Name, u.State.Word()))
	}
	info := actions.InfoConfig{Title: "Reverse tunnel: " + r.Tag, Sections: []actions.InfoSection{main}}
	if r.Exit != nil {
		return info
	}

	servers := actions.InfoSection{Title: "Servers that are a way out"}
	if r.State != nil {
		for _, s := range r.State.Servers {
			servers.Rows = append(servers.Rows, actions.InfoRow{Value: serverLine(s)})
		}
	}
	switch {
	case len(servers.Rows) > 0:
	case r.Status() == "Not connected":
		servers.Rows = []actions.InfoRow{{Value: fmt.Sprintf("None is connected. The link for one: 'dnstm reverse share -t %s'", r.Tag)}}
	case cfg.IsSingleMode() && cfg.Route.Active != r.Tag:
		servers.Rows = []actions.InfoRow{{Value: "None: another tunnel is active in single mode"}}
	default:
		servers.Rows = []actions.InfoRow{{Value: "None"}}
	}
	info.Sections = append(info.Sections, servers)
	return info
}

// domainsRow is the row with the domains of a tunnel.
func domainsRow(domains []string) actions.InfoRow {
	if len(domains) == 1 {
		return actions.InfoRow{Key: "Domain", Value: domains[0]}
	}
	return actions.InfoRow{Key: "Domains", Value: strings.Join(domains, ", ")}
}

// domainsLine is domainsRow as one text.
func domainsLine(t *config.TunnelConfig) string {
	row := domainsRow(t.AllDomains())
	return row.Key + ": " + row.Value
}

func serverLine(s reverse.Server) string {
	role := "stands by"
	if s.Main {
		role = "in use"
	}
	return fmt.Sprintf("%s  %s, since %s", reversesvc.Number(s.Number), role, localTime(s.Since))
}

func localTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// HandleReverseLogs shows the logs of its services, in one.
func HandleReverseLogs(ctx *actions.Context) error {
	cfg, tag, _, err := requireReverse(ctx)
	if err != nil {
		return err
	}
	var names []string
	for _, u := range GetReverseTunnel(cfg, tag).Units {
		names = append(names, u.Name)
	}
	return showServiceLogs(ctx, tag, names...)
}

// HandleReverseStart starts a reverse tunnel, or restarts it.
func HandleReverseStart(ctx *actions.Context) error {
	cfg, tag, exit, err := requireReverse(ctx)
	if err != nil {
		return err
	}
	if exit == nil {
		return HandleTunnelStart(ctx)
	}

	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}
	beginProgress(ctx, "Start Reverse Tunnel: "+tag)
	if err := installOnDemand(ctx, cfg); err != nil {
		return failProgress(ctx, err)
	}
	release := holdChange()
	defer release()
	wasEnabled, enabled := exit.Enabled, true
	exit.Enabled = &enabled
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	if err := startExit(tag); err != nil {
		exit.Enabled = wasEnabled
		if saveErr := cfg.Save(); saveErr != nil {
			ctx.Output.Warning("Failed to restore config: " + saveErr.Error())
		}
		return failProgress(ctx, fmt.Errorf("failed to start the reverse tunnel: %w", err))
	}
	release()
	return reportExit(ctx, exit)
}

// HandleReverseStop stops and disables a reverse tunnel.
func HandleReverseStop(ctx *actions.Context) error {
	cfg, tag, exit, err := requireReverse(ctx)
	if err != nil {
		return err
	}
	if exit == nil {
		return HandleTunnelStop(ctx)
	}
	if name := reversesvc.ServiceName(tag); !exit.IsEnabled() && !service.IsServiceRunning(name) && !service.IsServiceEnabled(name) {
		reportNoChange(ctx, fmt.Sprintf("Reverse tunnel '%s' is not running", tag))
		return nil
	}

	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}
	beginProgress(ctx, "Stop Reverse Tunnel: "+tag)
	defer holdChange()()
	wasEnabled, enabled := exit.Enabled, false
	exit.Enabled = &enabled
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	if err := reversesvc.Stop(tag); err != nil {
		exit.Enabled = wasEnabled
		if saveErr := cfg.Save(); saveErr != nil {
			ctx.Output.Warning("Failed to restore config: " + saveErr.Error())
		}
		return failProgress(ctx, fmt.Errorf("failed to stop the reverse tunnel: %w", err))
	}
	ctx.Output.Success(fmt.Sprintf("Reverse tunnel '%s' stopped", tag))
	endProgress(ctx)
	return nil
}

// HandleReverseRemove removes a reverse tunnel, or what is left of one that is
// not in the config.
func HandleReverseRemove(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}
	done := ""
	if tag := ctx.GetString("tag"); !slices.Contains(reversesvc.Strays(cfg), tag) {
		if err := cfg.Validate(); err != nil && !slices.Contains(cfg.ReverseTags(), tag) {
			return invalidConfigError(err)
		}
		_, _, exit, err := requireReverse(ctx)
		if err != nil {
			return err
		}
		if exit == nil {
			return HandleTunnelRemove(ctx)
		}
		done = ". This server is no longer a way out for " + strings.Join(exit.AllDomains(), ", ")
	}

	tag := ctx.GetString("tag")
	updated := *cfg
	updated.Exits = slices.DeleteFunc(slices.Clone(cfg.Exits), func(e config.ExitConfig) bool { return e.Tag == tag })
	if len(updated.Exits) != len(cfg.Exits) {
		if err := updated.Validate(); err != nil {
			return invalidConfigError(err)
		}
	}
	beginProgress(ctx, "Remove Reverse Tunnel: "+tag)
	defer holdChange()()
	// The config first: a failed save leaves everything as it was.
	if len(updated.Exits) != len(cfg.Exits) {
		if err := updated.Save(); err != nil {
			return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
		}
	}
	if err := reversesvc.Remove(tag); err != nil {
		return failProgress(ctx, strayLeft(tag, err))
	}
	ctx.Output.Success(fmt.Sprintf("Reverse tunnel '%s' removed%s", tag, done))
	endProgress(ctx)
	return nil
}

// strayLeft says that the service of a reverse tunnel could not be removed.
func strayLeft(tag string, err error) error {
	return fmt.Errorf("'%[1]s' is no longer in the config, but %[2]s is still installed: %[3]w\nFix the cause, then run 'dnstm reverse remove -t %[1]s --force' again", tag, reversesvc.ServiceName(tag), err)
}

// HandleReverseShare prints the link for the other server.
func HandleReverseShare(ctx *actions.Context) error {
	_, tag, exit, err := requireReverse(ctx)
	if err != nil {
		return err
	}
	if exit != nil {
		return actions.NewActionError(fmt.Sprintf("this server is the way out in '%s', and does not make the link", tag),
			"The restricted server does: 'dnstm reverse share -t <tag>' there")
	}
	return HandleTunnelShare(ctx)
}
