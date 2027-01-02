package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

// A tunnel with a long domain does not work in some networks: 'tunnel add' and
// 'tunnel status' say so. A reverse tunnel has no clients in such a network.
func TestLongDomainShown(t *testing.T) {
	const long, short = "new.example.org", "n.example.org"
	said := func(out *recorder) string {
		for _, call := range out.calls {
			if strings.Contains(call, "only short names") {
				return call[:strings.Index(call, ": ")]
			}
		}
		return ""
	}
	for _, tt := range []struct{ kind, domain, added, status string }{
		{"tunnel", long, "warning", "info"},
		{"tunnel", short, "", ""},
		{"reverse", long, "", ""},
	} {
		t.Run(tt.kind+" "+tt.domain, func(t *testing.T) {
			sharingServer(t, "multi", "first")
			ctx, out := reverseCommand("new")
			ctx.Values["domain"], ctx.Values["transport"], ctx.Values["backend"] = tt.domain, "vaydns", "web"
			add := HandleTunnelAdd
			if tt.kind == "reverse" {
				add = HandleReverseAdd
			}
			if err := add(ctx); err != nil {
				t.Fatal(err)
			}
			if got := said(out); got != tt.added {
				t.Errorf("add: %q in %q", got, out.calls)
			}

			ctx, out = reverseCommand("new")
			if err := HandleTunnelStatus(ctx); err != nil {
				t.Fatal(err)
			}
			if got := said(out); got != tt.status {
				t.Errorf("status: %q in %q", got, out.calls)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			page := &infoPage{}
			ctx.IsInteractive, ctx.Output = true, page
			if err := HandleTunnelStatus(ctx); err != nil {
				t.Fatal(err)
			}
			noted := false
			for _, row := range page.cfg.Sections[0].Rows {
				noted = noted || row.Key == "Note" && row.Value == actions.LongDomainNote(cfg.GetTunnelByTag("new"))
			}
			if noted != (tt.status != "") {
				t.Errorf("status in the menu: %+v", page.cfg.Sections[0].Rows)
			}
		})
	}
}
