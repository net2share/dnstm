package handlers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestUpgradeState(t *testing.T) {
	upgradeStatePath = filepath.Join(t.TempDir(), "upgrade.json")
	t.Cleanup(func() { upgradeStatePath = filepath.Join(config.ConfigDir, "upgrade.json") })

	if n, err := upgradesApplied(); err != nil || n != 0 {
		t.Fatalf("no state file: %d, %v; want 0 (set up before upgrade steps)", n, err)
	}
	if err := MarkUpgradesApplied(); err != nil {
		t.Fatal(err)
	}
	if n, err := upgradesApplied(); err != nil || n != len(upgradeSteps) {
		t.Fatalf("after a new install: %d, %v; want %d", n, err, len(upgradeSteps))
	}
	os.WriteFile(upgradeStatePath, []byte("{"), 0644)
	if _, err := upgradesApplied(); err == nil {
		t.Error("a corrupt state file was read as valid")
	}
}

func TestRetagTunnel(t *testing.T) {
	td := useTempTunnelsDir(t)
	tun := dnsttTunnel("socks", filepath.Join(td, "socks", "server.key"))
	retagTunnel(&tun, "socks-tunnel")
	if want := filepath.Join(td, "socks-tunnel", "server.key"); tun.Tag != "socks-tunnel" || tun.DNSTT.PrivateKey != want {
		t.Errorf("retagged: %s, key %s; want key %s", tun.Tag, tun.DNSTT.PrivateKey, want)
	}

	external := dnsttTunnel("socks", "/srv/keys/socks/server.key")
	retagTunnel(&external, "socks-tunnel")
	if external.DNSTT.PrivateKey != "/srv/keys/socks/server.key" {
		t.Errorf("a key outside the tunnel's directory moved: %s", external.DNSTT.PrivateKey)
	}

	slip := config.TunnelConfig{Tag: "socks", Transport: config.TransportSlipstream, Slipstream: &config.SlipstreamConfig{
		Cert: filepath.Join(td, "socks", "cert.pem"), Key: filepath.Join(td, "socks", "key.pem")}}
	retagTunnel(&slip, "s2")
	if slip.Slipstream.Cert != filepath.Join(td, "s2", "cert.pem") || slip.Slipstream.Key != filepath.Join(td, "s2", "key.pem") {
		t.Errorf("slipstream paths: %+v", slip.Slipstream)
	}
}

func TestFreeTunnelTag(t *testing.T) {
	td := useTempTunnelsDir(t)
	cfg := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("socks", ""), dnsttTunnel("socks-tunnel", "")}}
	os.MkdirAll(filepath.Join(td, "socks-tunnel-2"), 0750) // an orphaned directory
	if got := freeTunnelTag(cfg, "socks-tunnel", nil); got != "socks-tunnel-3" {
		t.Errorf("got %s, want socks-tunnel-3", got)
	}
	if got := freeTunnelTag(cfg, "x-tunnel", map[string]string{"x": "x-tunnel"}); got != "x-tunnel-2" {
		t.Errorf("a pending rename's tag was reused: %s", got)
	}
}
