package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"golang.org/x/net/publicsuffix"
)

func init() {
	actions.SetReverseHandler(actions.ActionReverseAdd, HandleReverseAdd)
	actions.SetReverseHandler(actions.ActionReverseJoin, HandleReverseJoin)
}

// loadForReverse loads the config for a new reverse tunnel, and returns its
// tag: the one given, or a free one like suggested.
func loadForReverse(ctx *actions.Context, suggested string) (cfg *config.Config, tag string, err error) {
	if err := CheckRequirements(ctx, true, true); err != nil {
		return nil, "", err
	}
	if cfg, err = LoadConfig(ctx); err != nil {
		return nil, "", fmt.Errorf("failed to load config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, "", invalidConfigError(err)
	}
	tag = router.NormalizeTag(ctx.GetString("tag"))
	if tag == "" {
		return cfg, actions.FreeReverseTag(cfg, suggested), nil
	}
	return cfg, tag, actions.CheckNewReverseTag(cfg, tag)
}

// HandleReverseAdd gives this server a way out: a tunnel with a backend of
// its own.
func HandleReverseAdd(ctx *actions.Context) error {
	if ctx.GetString("domain") == "" {
		return errors.New("--domain/-d is required\n\nUsage: dnstm reverse add -d DOMAIN [-t TAG]")
	}
	cfg, tag, err := loadForReverse(ctx, "")
	if err != nil {
		return err
	}
	tunnel, backend, err := newReverse(ctx, cfg, tag)
	if err != nil {
		return err
	}
	return createTunnel(ctx, tunnel, cfg, *backend)
}

// newReverse returns the tunnel and the backend for the answers in ctx.
func newReverse(ctx *actions.Context, cfg *config.Config, tag string) (*config.TunnelConfig, *config.BackendConfig, error) {
	port := ctx.GetInt("proxy-port")
	if port == 0 {
		port = cfg.FreeProxyPort()
	} else if err := cfg.CheckProxyPort(port); err != nil {
		return nil, nil, fmt.Errorf("invalid proxy port: %w", err)
	}
	// Where the tunnel delivers the streams.
	streams, err := proxy.FindAvailablePort()
	for err == nil && (streams == port || cfg.CheckProxyPort(streams) != nil) {
		streams, err = proxy.FindAvailablePort()
	}
	if err != nil {
		return nil, nil, err
	}
	secret := make([]byte, reverse.SecretSize)
	if _, err := rand.Read(secret); err != nil {
		return nil, nil, err
	}
	user, password := config.NewReverseLogin()
	mtu := ctx.GetInt("mtu")
	if mtu == 0 {
		mtu = config.DefaultMTU
	}
	tunnel := &config.TunnelConfig{
		Tag:       tag,
		Transport: config.TransportVayDNS,
		Backend:   tag,
		Domain:    ctx.GetString("domain"),
		VayDNS:    &config.VayDNSConfig{MTU: mtu, RecordType: ctx.GetString("record-type")},
	}
	return tunnel, &config.BackendConfig{
		Tag:     tag,
		Type:    config.BackendReverse,
		Address: fmt.Sprintf("127.0.0.1:%d", streams),
		Reverse: &config.ReverseConfig{Secret: hex.EncodeToString(secret), Proxy: fmt.Sprintf("127.0.0.1:%d", port), User: user, Password: password},
	}, nil
}

// showNewReverse says how to use a reverse tunnel that was just added, and
// ends the progress view.
func showNewReverse(ctx *actions.Context, cfg *config.Config, t *config.TunnelConfig, b *config.BackendConfig) error {
	link, _, err := shareLinks(t, b, clientcfg.GenerateOptions{})
	if err != nil {
		return failProgress(ctx, err)
	}
	if cfg.IsSingleMode() && cfg.Route.Active != t.Tag {
		ctx.Output.Warning(fmt.Sprintf("'%s' does not run yet, as another tunnel is active in single mode. To run it instead: 'dnstm router switch -t %s'. To run all: 'dnstm router mode multi'", t.Tag, t.Tag))
		ctx.Output.Println()
	}
	proxyHelp := []string{
		"SOCKS5 proxy for the programs on this server, with its login:",
		b.Reverse.ProxyURL(),
		"",
		"Try it once the other server has joined:",
		"ALL_PROXY=" + b.Reverse.ProxyURL() + " curl https://example.com",
	}
	showDNSRecords(ctx, t.Domain, router.QueryAddress(cfg, t.Tag))
	if ctx.IsInteractive {
		ctx.Output.Println()
		ctx.Output.Info("The next page shows the command for the other server, and the proxy")
		ctx.Output.EndProgress()
		showReverseShare(t, link, proxyHelp...) // the lines are too long for the box
		return nil
	}
	ctx.Output.Println()
	for _, line := range proxyHelp {
		ctx.Output.Println(line)
	}
	ctx.Output.Println()
	ctx.Output.Info("Private link:")
	ctx.Output.Println(link)
	ctx.Output.Println()
	for _, line := range joinHelp(link) {
		ctx.Output.Println(line)
	}
	ctx.Output.Println()
	ctx.Output.Println("To see the link again: dnstm reverse share -t " + t.Tag)
	ctx.Output.Println()
	return nil
}

// joinHelp says what to do with the link of a reverse tunnel.
func joinHelp(link string) []string {
	return []string{
		"On a server with free internet access, which becomes the way out,",
		"install dnstm and run:",
		"",
		"sudo dnstm reverse join '" + link + "'",
		"",
		"Or in its menu: Reverse tunnels → This server is the way out, and paste",
		"the link.",
		"",
		"Several servers can join with this link: one is in use, the others stand",
		"by. Keep it private, like a password: whoever has it can become the way",
		"out, and then sees where this server's programs connect to.",
	}
}

// cgnat are the addresses of carrier-grade NAT (RFC 6598).
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// nsName returns the usual name for this server in the DNS records of domain.
func nsName(domain string) string {
	_, parent, _ := strings.Cut(domain, ".")
	// The ending can have more than one part, such as co.uk.
	if ending, _ := publicsuffix.PublicSuffix(strings.ToLower(domain)); len(parent) <= len(ending) { // a whole domain for the tunnel
		parent = domain
	}
	if strings.EqualFold("ns."+parent, domain) {
		return "ns1." + parent
	}
	return "ns." + parent
}

// showDNSRecords prints the records that domain needs to lead to ip.
func showDNSRecords(ctx *actions.Context, domain, ip string) {
	ctx.Output.Info("DNS records, if you have not set them yet:")
	for _, line := range dnsRecords(domain, ip) {
		ctx.Output.Println("  " + line)
	}
	ctx.Output.Println(fmt.Sprintf("If %s already leads to another server, use another name in both records.", nsName(domain)))
}

// dnsRecords returns the records that lead the queries for domain to this
// server at ip, which may be an address behind NAT, or "".
func dnsRecords(domain, ip string) []string {
	kind := "A"
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.IsPrivate() || addr.IsLinkLocalUnicast() || cgnat.Contains(addr) {
		ip = "PUBLIC_IP_OF_THIS_SERVER"
	}
	if addr.Is6() { // the DNS router can listen only there
		kind = "AAAA"
	}
	ns := nsName(domain)
	return []string{fmt.Sprintf("%s.  %s  %s", ns, kind, ip), fmt.Sprintf("%s.  NS  %s.", domain, ns)}
}

// HandleReverseJoin makes this server the way out for the one that made the
// link.
func HandleReverseJoin(ctx *actions.Context) error {
	link := ctx.GetString("link") // in the menu
	if link == "" {
		link = ctx.GetArg(0)
	}
	if link == "" {
		return errors.New("the link is required: 'dnstm reverse add' on the other server prints it\n\nUsage: sudo dnstm reverse join '<link>' [-t TAG]")
	}
	exit, err := actions.ParseReverseLink(link)
	if err != nil {
		return err
	}
	if exit.Resolvers, err = actions.ParseResolvers(ctx.GetString("resolver")); err != nil {
		return err
	}
	if cfg, err := LoadConfig(ctx); err == nil {
		if old := actions.ExitToUpdate(cfg, exit); old != nil {
			return updateExit(ctx, cfg, old, exit)
		}
	}
	cfg, tag, err := loadForReverse(ctx, exit.Tag)
	if err != nil {
		return err
	}
	if err := actions.CheckNewExit(cfg, exit); err != nil {
		return err
	}
	enabled := true
	exit.Tag, exit.Enabled = tag, &enabled
	updated := *cfg
	updated.Exits = append(slices.Clone(cfg.Exits), *exit)
	if err := updated.Validate(); err != nil {
		return err
	}

	beginProgress(ctx, "Join: "+tag)
	if err := installOnDemand(ctx, &updated); err != nil {
		return failProgress(ctx, err)
	}
	release := holdChange()
	defer release()
	if err := updated.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	*cfg = updated
	ctx.Output.Status("Configuration saved")
	if err := startExit(tag); err != nil {
		return failProgress(ctx, fmt.Errorf("'%[1]s' was added, but did not start: %[2]w\nFix the cause, then run 'dnstm reverse start -t %[1]s'", tag, err))
	}
	ctx.Output.Status("Service started")
	release() // everything is in place, so waiting may be cut short
	return reportExit(ctx, exit)
}

// updateExit gives a way out what a newer link of its tunnel says, such as
// another domain.
func updateExit(ctx *actions.Context, cfg *config.Config, old, exit *config.ExitConfig) error {
	if err := CheckRequirements(ctx, true, true); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}
	if tag := ctx.GetString("tag"); tag != "" && !strings.EqualFold(tag, old.Tag) {
		return actions.NewActionError(fmt.Sprintf("this server is a way out in this tunnel already, as '%s'", old.Tag), "To give it the new link, leave out --tag")
	}
	if err := actions.CheckNewExit(cfg, exit); err != nil {
		return err
	}
	if ctx.GetString("resolver") == "" {
		exit.Resolvers = old.Resolvers
	}
	enabled := true
	exit.Tag, exit.Enabled, exit.MaxQnameLen = old.Tag, &enabled, old.MaxQnameLen
	updated := *cfg
	updated.Exits = slices.Clone(cfg.Exits)
	*updated.GetExitByTag(old.Tag) = *exit
	if err := updated.Validate(); err != nil {
		return err
	}

	beginProgress(ctx, "Update: "+exit.Tag)
	if err := installOnDemand(ctx, &updated); err != nil {
		return failProgress(ctx, err)
	}
	err := changeServices(ctx, func() error {
		if err := updated.Save(); err != nil {
			return errors.Join(fmt.Errorf("failed to save config: %w", err), router.ErrNotApplied)
		}
		return startExit(exit.Tag)
	}, func() []string { return []string{reversesvc.ServiceName(exit.Tag)} })
	if err != nil {
		return failProgress(ctx, err)
	}
	*cfg = updated
	ctx.Output.Status(fmt.Sprintf("'%s' now has the domains and settings of this link", exit.Tag))
	return reportExit(ctx, exit)
}

// startExit starts or restarts the service of an exit.
func startExit(tag string) error {
	if err := reversesvc.CreateService(tag, ""); err != nil {
		return err
	}
	return reversesvc.Start(tag)
}

// exitWait is how long a command waits for the tunnel of an exit. One that
// works needs a few seconds; the service goes on trying.
var exitWait = 20 * time.Second

// waitForExit waits until the tunnel of an exit works, and returns the last
// state, or nil if there was none.
func waitForExit(tag string) (last *reversesvc.State) {
	for deadline := time.Now().Add(exitWait); ; time.Sleep(exitWait / 80) {
		if s, err := readReverseState(tag); err == nil {
			last = s
		}
		if last != nil && last.Problem == "" || !time.Now().Before(deadline) {
			return last
		}
	}
}

// reportExit says whether the tunnel of an exit that was just started works,
// and ends the progress view.
func reportExit(ctx *actions.Context, exit *config.ExitConfig) error {
	if err := checkRunning([]string{reversesvc.ServiceName(exit.Tag)}); err != nil {
		return failProgress(ctx, err)
	}
	domains := strings.Join(exit.AllDomains(), ", ")
	ctx.Output.Info(fmt.Sprintf("Waiting for the tunnel to %s...", domains))
	releaseLock() // everything is saved, so other commands need not wait too
	s := waitForExit(exit.Tag)
	if s != nil && s.Problem == "" {
		ctx.Output.Success(fmt.Sprintf("The tunnel works. This server is now a way out for %s", domains))
		ctx.Output.Info("The other server lists it as " + reversesvc.Number(s.Number))
		endProgress(ctx)
		return nil
	}
	problem := "its service does not say why"
	if s != nil {
		problem = s.Problem
	}
	return failProgress(ctx, fmt.Errorf("the tunnel does not work yet: %s\n"+
		"dnstm goes on trying through %s. Check that the reverse tunnel runs on the other server, and the DNS records of %s. To see how it goes: 'dnstm reverse status -t %s'",
		problem, strings.Join(exit.ResolvedResolvers(), ", "), domains, exit.Tag))
}
