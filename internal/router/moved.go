package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/transport"
)

// FollowAddress regenerates the active single-mode tunnel's unit if the
// address in it is no longer on the server, so that starting the tunnel can
// work again. Any other unit is left as it is, also one that names another
// address than dnstm would choose now.
func FollowAddress(cfg *config.Config) error {
	tag := cfg.Route.Active
	if !cfg.IsSingleMode() || cfg.GetTunnelByTag(tag) == nil {
		return nil
	}
	old, ok := boundAddress(tag)
	if !ok || !addressGone(old) {
		return nil
	}
	// The address may be back soon, and a bridge such as Docker's must not
	// take its place: systemd keeps trying the unit as it is.
	if !network.ExternalIPIsUplink() {
		return fmt.Errorf("the address %s is not on this server, and no new one was found that is public or on the default route; tunnel '%s' was left as it is. To move it anyway, switch to multi mode with 'dnstm router mode multi', and then back", old, tag)
	}
	r, err := New(cfg)
	if err != nil {
		return err
	}
	unit, err := r.prepareUnit(tag, ServiceModeSingle)
	if err != nil {
		return fmt.Errorf("the address %s is no longer on this server: %w", old, err)
	}
	if err := unit.plan.UpdateService(GetServiceName(tag)); err != nil {
		return fmt.Errorf("tunnel '%s': %w", tag, err)
	}
	if now, ok := boundAddress(tag); ok {
		noteMoved(old, now, tag)
	}
	return nil
}

func noteMoved(old, now netip.Addr, tag string) {
	notice.Warnf("the address %s is no longer on this server; tunnel '%s' now uses %s", old, tag, now)
}

// PlanUnit works out the unit of a tunnel whose settings have changed, and
// returns what writes it; a service that runs is left running. In single mode,
// the tunnel stays on its address if the server still has that, also if dnstm
// would choose another one now: the DNS records lead there. If it is gone, the
// tunnel moves only where FollowAddress would move it.
func PlanUnit(cfg *config.Config, tag string) (write func() error, err error) {
	r, err := New(cfg)
	if err != nil {
		return nil, err
	}
	var unit *pendingUnit
	var gone netip.Addr
	if cfg.IsMultiMode() || cfg.Route.Active != tag {
		unit, err = r.prepareUnit(tag, ServiceModeMulti)
	} else if addr, ok := boundAddress(tag); ok && !addr.IsLoopback() && !addressGone(addr) {
		unit, err = r.planUnit(cfg.GetTunnelByTag(tag), &transport.BuildOptions{BindHost: addr.String(), BindPort: 53, Proxy: cfg.GetBackendByTag(config.BuiltinSocksTag)})
	} else if onlyOtherAddress() {
		return nil, fmt.Errorf("this server has no address now that is public or on the default route, so tunnel '%s' was left as it is. To move it to another one anyway, switch to multi mode with 'dnstm router mode multi', and then back", tag)
	} else {
		gone = addr
		unit, err = r.prepareUnit(tag, ServiceModeSingle)
	}
	if err != nil {
		return nil, err
	}
	return func() error {
		if err := unit.plan.WriteService(GetServiceName(tag)); err != nil {
			return err
		}
		if now, ok := boundAddress(tag); ok && gone.IsValid() {
			noteMoved(gone, now, tag)
		}
		return nil
	}, nil
}

// RestoreUnit creates the tunnel's unit if it is missing, as after a 'config
// load' that failed halfway, and the one of its reverse service. One that
// exists is left as it is, also if the admin has masked it or keeps it elsewhere.
// So is a tunnel that still runs although its unit was deleted.
func RestoreUnit(cfg *config.Config, tag string) error {
	name := GetServiceName(tag)
	t := cfg.GetTunnelByTag(tag)
	restored, address := false, ""
	if service.UnitMissing(name) {
		mode := ServiceModeMulti
		if cfg.IsSingleMode() && cfg.Route.Active == tag {
			mode = ServiceModeSingle
			// As in FollowAddress: it would stay on the address of a bridge.
			if onlyOtherAddress() {
				return fmt.Errorf("its service is missing, and this server has no address that is public or on the default route. To create it anyway, run 'dnstm router switch -t %s'", tag)
			}
		}
		r, err := New(cfg)
		if err != nil {
			return err
		}
		unit, err := r.prepareUnit(tag, mode)
		if err == nil {
			err = unit.plan.WriteService(name)
		}
		if err != nil {
			return fmt.Errorf("its service is missing, and cannot be created: %w", err)
		}
		restored = true
		if addr, ok := boundAddress(tag); ok && mode == ServiceModeSingle {
			address = ", and listens on " + addr.String()
		}
	}
	if t != nil && cfg.IsReverse(t) && service.UnitMissing(reversesvc.ServiceName(tag)) {
		if err := reversesvc.CreateService(tag, name); err != nil {
			return fmt.Errorf("its service is missing, and cannot be created: %w", err)
		}
		restored = true
	}
	if restored {
		notice.Warnf("the service of tunnel '%s' was missing; it was created again%s", tag, address)
	}
	return nil
}

// onlyOtherAddress reports whether the server has an address, but none that is
// public or on the default route. It is replaced in tests.
var onlyOtherAddress = func() bool {
	_, err := network.GetExternalIP()
	return err == nil && !network.ExternalIPIsUplink()
}

// QueryAddress returns the address on which the queries for the tunnel tag
// arrive, to which its DNS records have to lead, or "". It may be one behind NAT.
func QueryAddress(cfg *config.Config, tag string) string {
	addr, ok := boundAddress(tag) // in multi mode, only the DNS router's counts
	if cfg.IsMultiMode() {
		host, _, _ := net.SplitHostPort(cfg.Listen.Address)
		var err error
		addr, err = netip.ParseAddr(host)
		ok = err == nil
	}
	if ok && !addr.IsLoopback() && !addr.IsUnspecified() {
		return addr.Unmap().String()
	}
	ip, _ := network.GetExternalIP()
	return ip
}

// ListensOutside reports whether the tunnel's service listens on an address that
// resolvers reach, as in single mode.
func ListensOutside(tag string) bool {
	addr, ok := boundAddress(tag)
	return ok && !addr.IsLoopback()
}

// boundAddress returns the address the tunnel's service listens on. With
// Shadowsocks it is in the generated config, not in the unit. A unit that is
// a link is the admin's: masked, or kept elsewhere.
func boundAddress(tag string) (netip.Addr, bool) {
	path := service.GetServicePath(GetServiceName(tag))
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return netip.Addr{}, false
	}
	unit, err := os.ReadFile(path)
	if err != nil {
		return netip.Addr{}, false
	}
	if addr, ok := unitAddress(string(unit)); ok {
		return addr, true
	}
	data, err := os.ReadFile(filepath.Join(config.TunnelsDir, tag, transport.GeneratedConfigFile))
	if err != nil {
		return netip.Addr{}, false
	}
	var ss struct {
		Server string `json:"server"`
	}
	if json.Unmarshal(data, &ss) != nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(ss.Server)
	return addr, err == nil
}

// listenFlag finds the listen address of slipstream-server, dnstt-server and
// vaydns-server on a command line without its quotes.
var listenFlag = regexp.MustCompile(`(?m)^ExecStart=.*? (?:--dns-listen-host|-udp) ([0-9.]+)(?::[0-9]+)?(?: |$)`)

func unitAddress(unit string) (netip.Addr, bool) {
	m := listenFlag.FindStringSubmatch(strings.ReplaceAll(unit, `"`, ""))
	if m == nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(m[1])
	return addr, err == nil
}

// addressGone reports whether the server cannot listen on addr because it
// does not have it. Trying it also gets net.ipv4.ip_nonlocal_bind right.
func addressGone(addr netip.Addr) bool {
	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, 0)))
	if err == nil {
		conn.Close()
	}
	return errors.Is(err, syscall.EADDRNOTAVAIL)
}
