package handlers

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/updater"
)

// The paths, names and config values that dnstm looks for on a server an
// older version set up. A new one here finds nothing there.
func TestServerNames(t *testing.T) {
	var out strings.Builder
	for _, n := range [][2]string{
		{"config", filepath.Join(config.ConfigDir, config.ConfigFile)},
		{"tunnel directory", (&config.TunnelConfig{Tag: "tag"}).Dir()},
		{"binary versions", updater.GetManifestPath()},
		{"upgrade steps run", upgradeStatePath},
		{"upgrade renames", renamePlanPath},
		{"lock", config.LockPath},
		{"dnstm", binary.DnstmPath},
		{"user", system.DnstmUser},
		{"tunnel unit", service.GetServicePath(router.GetServiceName("tag"))},
		{"router unit", service.GetServicePath(dnsrouter.ServiceName)},
		{"proxy unit", service.GetServicePath(proxy.ServiceName)},
		{"reverse unit", service.GetServicePath(reversesvc.ServiceName("tag"))},
		{"reverse state", reversesvc.StatePath("tag")},
		{"built-in backend", config.BuiltinSocksTag},
		{"backend type", string(config.BackendSOCKS)},
		{"backend type", string(config.BackendSSH)},
		{"backend type", string(config.BackendShadowsocks)},
		{"backend type", string(config.BackendCustom)},
		{"backend type", string(config.BackendReverse)},
		{"transport", string(config.TransportSlipstream)},
		{"transport", string(config.TransportDNSTT)},
		{"transport", string(config.TransportVayDNS)},
	} {
		fmt.Fprintf(&out, "%s: %s\n", n[0], n[1])
	}
	golden.Check(t, "server-names.txt", out.String())
}
