package actions

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	// Register reverse parent action (submenu)
	Register(&Action{
		ID:    ActionReverse,
		Use:   "reverse",
		Short: "Manage reverse tunnels, for fast uploads from a restricted server",
		Long: "Manage reverse tunnels.\n\nThe programs on a restricted server get a way out through another server. They upload fast and download slowly. For downloads, a direct tunnel is better: run vaydns-client on the restricted server. " +
			"A reverse tunnel might also help if the restricted server cannot reach any DNS resolver itself, because it only has to answer queries.\n" +
			"  1. On the restricted server: dnstm reverse add -d DOMAIN\n" +
			"  2. On a server with free internet access: the 'dnstm reverse join' command that the first one prints\n\n" +
			"The other commands work on both servers.",
		MenuLabel:         "Reverse tunnels",
		IsSubmenu:         true,
		RequiresInstalled: true,
	})

	// Register reverse.add action
	Register(&Action{
		ID:        ActionReverseAdd,
		Exclusive: true,
		Parent:    ActionReverse,
		Use:       "add",
		Short:     "Give this server a way out through another server",
		Long: "Create a reverse tunnel on the restricted server: a VayDNS tunnel, and a SOCKS5 proxy for the programs on this server. They upload fast through it, and download slowly.\n\n" +
			"It prints the command for the other server, which has free internet access and becomes the way out.",
		MenuLabel:         "This server is restricted",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Inputs: []InputField{
			{
				Name:        "domain",
				Label:       "Domain",
				ShortFlag:   'd',
				Type:        InputTypeText,
				Required:    true,
				Description: "Domain of the tunnel, such as r.example.com. Its NS record points to this server. If there are other tunnels, use a different registered domain than theirs",
				MenuCheck: func(ctx *Context, v string) error {
					v = config.NormalizeDomain(v)
					if ctx.Config != nil {
						if err := ctx.Config.CheckNewDomain(v); err != nil {
							return err
						}
					}
					return usableReverse(v, "", 0)
				},
				MenuAdvice: func(ctx *Context, v string) *tui.ConfirmConfig { return AdviseDomain(ctx.Config, v) },
			},
			{
				Name:            "tag",
				Label:           "Tag",
				ShortFlag:       't',
				Type:            InputTypeText,
				Description:     "Name of the reverse tunnel (generated if omitted)",
				DescriptionFunc: func(*Context) string { return "Name of the reverse tunnel" },
				DefaultFunc:     func(ctx *Context) string { return FreeReverseTag(ctx.Config, "") },
				MenuCheck:       checkNewReverseTag,
			},
			{
				Name:        "proxy-port",
				Label:       "Proxy Port",
				Type:        InputTypeNumber,
				Description: "Port of the SOCKS5 proxy on 127.0.0.1 for the programs on this server (1080 or the next free one if omitted)",
				DescriptionFunc: func(*Context) string {
					return "Port of the SOCKS5 proxy on 127.0.0.1, for the programs on this server"
				},
				DefaultFunc: func(ctx *Context) string {
					if ctx.Config == nil {
						return ""
					}
					return strconv.Itoa(ctx.Config.FreeProxyPort())
				},
				MenuCheck: func(ctx *Context, v string) error {
					port, _ := strconv.Atoi(v)
					if ctx.Config == nil {
						return nil
					}
					return ctx.Config.CheckProxyPort(port)
				},
			},
			{
				Name:            "advanced",
				Label:           "Advanced options?",
				Type:            InputTypeSelect,
				Required:        true,
				Description:     "DNS record type and MTU. The defaults suit most servers.",
				Options:         []SelectOption{{Label: "No", Value: "no"}, {Label: "Yes", Value: "yes"}},
				InteractiveOnly: true,
			},
			{
				Name:        "record-type",
				Label:       "DNS Record Type",
				Type:        InputTypeSelect,
				Required:    true,
				Options:     recordTypeOptions(),
				Description: "DNS record type (" + strings.Join(config.ValidVayDNSRecordTypes, ", ") + "). Default: txt",
				DescriptionFunc: func(*Context) string {
					return "The type of the DNS answers that carry the data"
				},
				ShowIf: advancedReverse,
			},
			{
				Name:        "mtu",
				Label:       "MTU",
				Type:        InputTypeNumber,
				Description: fmt.Sprintf("DNS packet MTU (512-1400; at least %d with the record type a)", config.MinMTURecordTypeA),
				Default:     strconv.Itoa(config.DefaultMTU),
				MenuCheck: func(ctx *Context, v string) error {
					mtu, _ := strconv.Atoi(v)
					if mtu < 512 || mtu > 1400 {
						return errors.New("MTU must be a number between 512 and 1400")
					}
					return usableReverse(config.NormalizeDomain(ctx.GetString("domain")), ctx.GetString("record-type"), mtu)
				},
				ShowIf: advancedReverse,
			},
		},
	})

	// Register reverse.join action
	Register(&Action{
		ID:        ActionReverseJoin,
		Exclusive: true,
		Parent:    ActionReverse,
		Use:       "join <link>",
		Short:     "Make this server the way out for another server",
		Long: "Make this server, which has free internet access, the way out for the server that made the link ('dnstm reverse add' prints it).\n\n" +
			"The link holds a secret. In the command, other users can see it in the process list, and sudo writes it to the system's log. With - in its place, it is asked for, or read from standard input.\n\n" +
			"Several servers can join with the same link: one is in use, the others stand by.\n\n" +
			"If this server has joined already, and the other one has got other domains or settings since then, use its new link here in the same way. The name and the resolvers stay.",
		MenuLabel:         "This server is the way out",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Inputs: []InputField{
			{
				Name:            "link",
				Label:           "Link",
				Type:            InputTypeText,
				Required:        true,
				Description:     "The dnst:// link from the restricted server",
				InteractiveOnly: true,
				MenuCheck: func(ctx *Context, v string) error {
					exit, err := ParseReverseLink(v)
					if err != nil {
						return err
					}
					return CheckNewExit(ctx.Config, exit)
				},
			},
			{
				Name:        "tag",
				Label:       "Tag",
				ShortFlag:   't',
				Type:        InputTypeText,
				Description: "Name of the reverse tunnel on this server (the one in the link if omitted)",
				DescriptionFunc: func(*Context) string {
					return "Name of the reverse tunnel on this server"
				},
				DefaultFunc: func(ctx *Context) string {
					exit, err := ParseReverseLink(ctx.GetString("link"))
					if err != nil {
						return ""
					}
					return FreeReverseTag(ctx.Config, exit.Tag)
				},
				MenuCheck: checkNewReverseTag,
				ShowIf:    func(ctx *Context) bool { return !updatesExit(ctx) },
			},
			{
				Name:        "resolver",
				Label:       "DNS Resolvers",
				Type:        InputTypeList,
				Description: fmt.Sprintf("DNS resolver: an address (UDP), or tcp://, tls:// or https:// before one. Up to %d, separated by commas or with several flags, are used together (default %s)", maxResolvers, strings.Join(config.DefaultResolvers, ",")),
				DescriptionFunc: func(*Context) string {
					return fmt.Sprintf("The DNS servers that the tunnel goes through, up to %d, used together. An address, or one with tcp://, tls:// or https:// before it", maxResolvers)
				},
				DefaultFunc: func(*Context) string { return strings.Join(config.DefaultResolvers, ", ") },
				Validate: func(v string) error {
					_, err := ParseResolvers(v)
					return err
				},
				ShowIf: func(ctx *Context) bool { return !updatesExit(ctx) },
			},
		},
	})

	// Register reverse.list action
	Register(&Action{
		ID:           ActionReverseList,
		Parent:       ActionReverse,
		Use:          "list",
		Short:        "List the reverse tunnels of this server",
		Long:         "List the reverse tunnels of this server, both those that give it a way out and those for which it is the way out",
		MenuLabel:    "List",
		RequiresRoot: true,
	})

	// Register reverse.status action
	Register(&Action{
		ID:           ActionReverseStatus,
		Parent:       ActionReverse,
		Use:          "status",
		Short:        "Show the status of a reverse tunnel",
		Long:         "Show whether a reverse tunnel works: on the restricted server, which servers are connected; on the way out, since when it works, or what is wrong",
		MenuLabel:    "Status",
		RequiresRoot: true,
		Args:         reverseTag(),
	})

	// Register reverse.logs action
	Register(&Action{
		ID:           ActionReverseLogs,
		Parent:       ActionReverse,
		Use:          "logs",
		Short:        "Show the logs of a reverse tunnel",
		Long:         "Show recent logs of a reverse tunnel. They never name the sites that programs connect to.",
		MenuLabel:    "Logs",
		RequiresRoot: true,
		Args:         reverseTag(),
		Inputs: []InputField{
			{
				Name:      "lines",
				Label:     "Number of lines",
				ShortFlag: 'n',
				Type:      InputTypeNumber,
				Default:   "50",
			},
		},
	})

	// Register reverse.start action
	Register(&Action{
		ID:                ActionReverseStart,
		Exclusive:         true,
		Parent:            ActionReverse,
		Use:               "start",
		Short:             "Start a reverse tunnel (enables and starts)",
		Long:              "Enable and start a reverse tunnel, or restart it if it is already running",
		MenuLabel:         "Start",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args:              reverseTag(),
	})

	// Register reverse.stop action
	Register(&Action{
		ID:           ActionReverseStop,
		Exclusive:    true,
		Parent:       ActionReverse,
		Use:          "stop",
		Short:        "Stop a reverse tunnel (stops and disables)",
		Long:         "Stop and disable a reverse tunnel. If this server is the way out, one that stands by takes its place.",
		MenuLabel:    "Stop",
		RequiresRoot: true,
		Args:         reverseTag(),
	})

	// Register reverse.remove action
	Register(&Action{
		ID:           ActionReverseRemove,
		Exclusive:    true,
		Parent:       ActionReverse,
		Use:          "remove",
		Short:        "Remove a reverse tunnel",
		Long:         "Remove a reverse tunnel from this server",
		MenuLabel:    "Remove",
		RequiresRoot: true,
		Args:         reverseTag(),
		Confirm:      &confirmReverseRemove,
		// So that the menu notices if another session changes the answer's
		// meaning meanwhile.
		MenuConfirm: func(*Context) *ConfirmConfig { return &confirmReverseRemove },
	})

	// Register reverse.share action
	Register(&Action{
		ID:           ActionReverseShare,
		Parent:       ActionReverse,
		Use:          "share",
		Short:        "Print the link for the other server again",
		Long:         "Print the dnst:// link for 'dnstm reverse join' again. Only the restricted server has it.",
		MenuLabel:    "Share",
		RequiresRoot: true,
		Args:         reverseTag(),
	})
}

var confirmReverseRemove = ConfirmConfig{
	Message:         "Remove reverse tunnel?",
	Description:     "Its service is all that is left of it.", // not in the config
	DescriptionFunc: describeReverseRemove,
	DefaultNo:       true,
	ForceFlag:       "force",
	Check: func(ctx *Context) error {
		tag := ctx.GetString("tag")
		if ctx.Config == nil || slices.Contains(ctx.Config.ReverseTags(), tag) || slices.Contains(reversesvc.Strays(ctx.Config), tag) {
			return nil
		}
		if err := ctx.Config.Validate(); err != nil { // it may hide this tag
			return fmt.Errorf("current configuration is invalid: %w", err)
		}
		return ReverseNotFoundError(tag)
	},
}

// describeReverseRemove says what removing means on this side.
func describeReverseRemove(ctx *Context) string {
	if ctx.Config != nil && ctx.Config.GetExitByTag(ctx.GetString("tag")) != nil {
		return "This server is then no longer a way out. It can join again with the same link."
	}
	return describeTunnelRemove(ctx)
}

// describeTunnelRemove says what removing the tunnel of a reverse tunnel means.
func describeTunnelRemove(ctx *Context) string {
	if ctx.Config == nil {
		return ""
	}
	if t := ctx.Config.GetTunnelByTag(ctx.GetString("tag")); t == nil || !ctx.Config.IsReverse(t) {
		return ""
	}
	return "This also deletes the key and the secret: the link no longer works, and the other servers must join with a new one."
}

func reverseTag() *ArgsSpec {
	return &ArgsSpec{
		Name:        "tag",
		Description: "Tag of the reverse tunnel",
		Required:    true,
		Resolve:     (*config.Config).ResolveReverseTag,
	}
}

func recordTypeOptions() []SelectOption {
	var options []SelectOption
	for _, t := range config.ValidVayDNSRecordTypes {
		options = append(options, SelectOption{Label: strings.ToUpper(t), Value: t})
	}
	return options
}

// advancedReverse shows a question of reverse add only on request.
func advancedReverse(ctx *Context) bool {
	return !ctx.IsInteractive || ctx.GetString("advanced") == "yes"
}

// usableReverse refuses settings with which the tunnel cannot work.
func usableReverse(domain, recordType string, mtu int) error {
	t := config.TunnelConfig{Transport: config.TransportVayDNS, Domain: domain, VayDNS: &config.VayDNSConfig{RecordType: recordType, MTU: mtu}}
	return t.CheckUsable()
}

func checkNewReverseTag(ctx *Context, v string) error {
	return CheckNewReverseTag(ctx.Config, router.NormalizeTag(v))
}

// CheckNewReverseTag checks the tag of a new reverse tunnel. cfg may be nil.
func CheckNewReverseTag(cfg *config.Config, tag string) error {
	if err := router.ValidateTag(tag); err != nil {
		return err
	}
	if cfg != nil {
		if taken := cfg.ReverseTagTaken(tag); taken != "" {
			return fmt.Errorf("the tag '%s' is already in use", taken)
		}
	}
	return nil
}

// FreeReverseTag returns want, or want-2, want-3, ..., whichever is free. For
// one that cannot be a tag, it makes one up. cfg may be nil.
func FreeReverseTag(cfg *config.Config, want string) string {
	want = router.NormalizeTag(want)
	for router.ValidateTag(want) != nil {
		want = router.GenerateName()
	}
	tag := want
	for i := 2; cfg != nil && cfg.ReverseTagTaken(tag) != ""; i++ {
		number := fmt.Sprintf("-%d", i)
		tag = strings.TrimRight(want[:min(len(want), router.MaxTagLen-len(number))], "-") + number
	}
	return tag
}

// ParseReverseLink returns what a link says about a reverse tunnel, for the
// server that becomes the way out. Its tag may not be a valid one.
func ParseReverseLink(link string) (*config.ExitConfig, error) {
	c, err := clientcfg.DecodeReverse(link)
	if err != nil {
		return nil, err
	}
	if c.Backend.Type != string(config.BackendReverse) {
		what := "this link is for clients of a tunnel"
		if b := config.BackendType(c.Backend.Type); slices.Contains(config.GetBackendTypes(), b) {
			what += fmt.Sprintf(" with the backend %s", b)
		}
		return nil, NewActionError(what+", not for a reverse tunnel",
			"The right one is made on the other server, the restricted one: 'dnstm reverse add'")
	}
	if t := c.Transport.Type; t != string(config.TransportVayDNS) {
		return nil, fmt.Errorf("this link needs a newer dnstm: it does not know reverse tunnels over '%s'", strings.Trim(fmt.Sprintf("%.40q", t), `"`))
	}
	exit := &config.ExitConfig{
		Tag:         c.Tag,
		Domain:      config.NormalizeDomain(c.Transport.Domain),
		Domains:     config.NormalizeDomains(c.Transport.Domains),
		PubKey:      c.Transport.PubKey,
		Secret:      c.Backend.Secret,
		RecordType:  c.Transport.RecordType,
		IdleTimeout: c.Transport.IdleTimeout,
		KeepAlive:   c.Transport.KeepAlive,
	}
	check := *exit
	check.Tag = "link"
	if err := check.Check(); err != nil {
		return nil, fmt.Errorf("%w (%w)", clientcfg.ErrDamaged, err)
	}
	return exit, nil
}

// ExitToUpdate returns the exit that has the tunnel of a newer link, which says
// something else about it, such as another domain, or nil. cfg may be nil.
func ExitToUpdate(cfg *config.Config, link *config.ExitConfig) *config.ExitConfig {
	if cfg == nil {
		return nil
	}
	for i := range cfg.Exits {
		e := &cfg.Exits[i]
		if sameTunnel(e, link) && !(slices.EqualFunc(e.AllDomains(), link.AllDomains(), strings.EqualFold) && linkSettings(e) == linkSettings(link)) {
			return e
		}
	}
	return nil
}

// exitSettings are the settings of an exit that come with the link.
type exitSettings struct {
	recordType      string
	idle, keepAlive time.Duration
}

// linkSettings returns them with the defaults of vaydns-client, which a config
// may name and a link leaves out.
func linkSettings(e *config.ExitConfig) exitSettings {
	times := config.VayDNSConfig{IdleTimeout: e.IdleTimeout, KeepAlive: e.KeepAlive}
	idle, _ := time.ParseDuration(times.ResolvedVayDNSIdleTimeout())
	keepAlive, _ := time.ParseDuration(times.ResolvedVayDNSKeepAlive())
	return exitSettings{cmp.Or(e.RecordType, "txt"), idle, keepAlive}
}

// sameTunnel reports whether two exits are in one tunnel.
func sameTunnel(a, b *config.ExitConfig) bool {
	return strings.EqualFold(a.PubKey, b.PubKey) && strings.EqualFold(a.Secret, b.Secret)
}

// updatesExit reports whether the link in ctx only updates a way out, so that
// its tag and resolvers stay.
func updatesExit(ctx *Context) bool {
	exit, err := ParseReverseLink(ctx.GetString("link"))
	return err == nil && ExitToUpdate(ctx.Config, exit) != nil
}

// CheckNewExit refuses a second exit for one domain: it would only be another
// way out on the same server, or a leftover of an older link. cfg may be nil.
func CheckNewExit(cfg *config.Config, exit *config.ExitConfig) error {
	if cfg == nil {
		return nil
	}
	old := ExitToUpdate(cfg, exit)
	for i := range cfg.Exits {
		e := &cfg.Exits[i]
		for _, d := range e.AllDomains() {
			if e != old && config.HasDomain(exit.AllDomains(), d) {
				if old == nil && sameTunnel(e, exit) && exit.Resolvers == nil {
					return NewActionError(fmt.Sprintf("this server has already joined %s, as '%s'", d, e.Tag),
						fmt.Sprintf("The link has nothing new. To see how the tunnel goes: 'dnstm reverse status -t %s'", e.Tag))
				}
				return NewActionError(fmt.Sprintf("this server has already joined %s, as '%s'", d, e.Tag),
					fmt.Sprintf("For a new link, remove the old one first: 'dnstm reverse remove -t %s --force'", e.Tag))
			}
		}
	}
	return nil
}

// maxResolvers is how many resolvers a new way out may have. Config files may
// have more: up to v0.9.2, there was no limit.
const maxResolvers = 5

// ParseResolvers splits a list of resolvers at commas and spaces, and checks
// them. The default ones are returned as nil.
func ParseResolvers(list string) ([]string, error) {
	resolvers := strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
	if len(resolvers) > maxResolvers {
		return nil, fmt.Errorf("%d resolvers are too many: use at most %d", len(resolvers), maxResolvers)
	}
	for _, r := range resolvers {
		if _, _, err := config.ParseResolver(r); err != nil {
			return nil, err
		}
		if err := config.CheckResolverPort(r); err != nil {
			return nil, fmt.Errorf("resolver '%s': %w", r, err)
		}
	}
	if len(resolvers) == 0 || slices.Equal(resolvers, config.DefaultResolvers) {
		return nil, nil
	}
	return resolvers, nil
}

// SetReverseHandler sets the handler for a reverse tunnel action.
func SetReverseHandler(actionID string, handler Handler) {
	SetHandler(actionID, handler)
}
