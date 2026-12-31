# Architecture

## Overview

dnstm manages DNS tunnel services on Linux servers. It supports three transport protocols (Slipstream, DNSTT, and VayDNS) and five backend types.

## Transport Types

| Transport    | Description                                                |
| ------------ | ---------------------------------------------------------- |
| `slipstream` | DNS tunnel with TLS encryption                             |
| `dnstt`      | Classic DNS tunnel with Curve25519 encryption              |
| `vaydns`     | Our own DNS tunnel, suggested for new tunnels              |

Transports forward traffic to backends:

| Backend Type  | Description                        | Transport Support |
| ------------- | ---------------------------------- | ----------------- |
| `socks`       | Built-in SOCKS5 proxy (`dnstm socks serve`) | All               |
| `ssh`         | Built-in SSH server                | All               |
| `shadowsocks` | Shadowsocks server (SIP003 plugin) | Slipstream only   |
| `custom`      | Custom target address              | All               |
| `reverse`     | Way out through another server (`dnstm reverse serve`) | VayDNS only       |

## Operating Modes

### Single-Tunnel Mode

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/single-mode-dark.svg">
  <img src="images/single-mode-light.svg" alt="Single mode: DNS resolvers send the queries to port 53 of your server, where the active tunnel listens. It hands the traffic to its backend, which connects to the internet.">
</picture>

- One transport handles DNS queries at a time
- Active transport binds directly to port 53 on the external IP
- Lower overhead (no router process)
- Switch tunnels with `dnstm router switch -t <tag>`

### Multi-Tunnel Mode

Each query goes through the router first.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/multi-mode-dark.svg">
  <img src="images/multi-mode-light.svg" alt="Multi mode: DNS resolvers send the queries to port 53 of your server, where the DNS router listens. It passes each query on to the tunnel of that domain. The tunnels listen on 127.0.0.1, from port 5310 on, and hand the traffic to their backends, which connect to the internet.">
</picture>

- All transports run simultaneously
- DNS router on port 53 routes queries by domain
- Each transport runs on its own port (5310+)
- Domain-based routing

## Components

### Router (`/etc/dnstm/config.json`)

Central configuration managing:

- Operating mode (single/multi)
- Tunnels and backends
- Routing rules

### DNS Router Service (`dnstm-dnsrouter`)

Runs in multi-mode only. Listens on port 53 and routes each DNS query to the tunnel with the longest matching domain, so `t.example.com` is not shadowed by `example.com`. Queries for other domains, and for those of stopped tunnels, are answered with `REFUSED`, as other DNS servers do (over UDP at most 1,000 per second). So are those for a tunnel that has been down for more than 2 seconds; a shorter restart goes unnoticed, as resolvers ask again. But if the domain of a stopped tunnel is below that of another one, its queries go to the other one. For a name above a tunnel's domain, the answer is that it has no records, which resolvers may remember for 5 minutes. It is enabled while multi mode runs, so it comes back at boot, and disabled when it stops or the mode switches to single. Adding or starting a tunnel in multi mode starts it if it is down; `dnstm install --mode multi` alone does not start it.

It forwards standard queries only, with names of at most 255 bytes. It keeps one socket per tunnel, or two for VayDNS, and rewrites each query's transaction ID to one it tracks for that tunnel, so it holds no goroutine or socket per query. At most 65,536 queries per tunnel wait for an answer, each for 5 to 6 seconds; only when that many are waiting is the oldest dropped to make room. A freed ID is reused last, and an answer that carries a question must match its query's. Per-query problems are logged at most once a minute per kind.

`vaydns-server` remembers what each network of resolvers can do, such as large answers or TCP. With `vaydns-server` v0.4.1 or later, the router lets it tell them apart: over UDP and TCP, it asks the tunnel from a loopback address of its own for each network (an IPv4 /24 or IPv6 /48). These are `127.A.B.1`, with A from 1 to 254. Up to 4,096 networks per tunnel have one. A new one then gets the address of a network that has not asked for 10 minutes; if there is none, it shares 127.0.0.1. The addresses differ after each start of the router.

All other tunnels are asked from 127.0.0.1 alone, and so is VayDNS up to v0.4.0 or of an unknown version, on Linux before 5.7, and if a firewall on the server lets only 127.0.0.1 through to the tunnel. The router checks this for each VayDNS tunnel every 5 seconds, with queries from 127.255.0.1, and logs changes. It asks the program that runs for its version, so a newer `vaydns-server` counts once the tunnel has been restarted.

It also answers over TCP. Resolvers ask there when an answer over UDP is late, and some, such as Knot Resolver, stop using a server for an hour or more after a short interruption if it does not answer over TCP either. A VayDNS tunnel whose `vaydns-server` accepts TCP gets such queries over TCP. The other tunnels get them over UDP. At most 512 connections are open at once, each for up to 30 seconds after its last query; at the limit, the resolver with the most loses the one idle the longest. A resolver's connection stays open when a tunnel restarts. If another program holds the TCP port, the router logs it and answers over UDP alone.

In single mode, the active tunnel binds the port itself, so it is up to that tunnel whether TCP is answered. VayDNS does; DNSTT and Slipstream do not.

### Tunnel Services (`dnstm-<tag>`)

Individual systemd services for each configured tunnel. In multi mode each listens on 127.0.0.1 at its own port (assigned from 5310 up); in single mode only the active tunnel runs, on port 53 of the external address. A running tunnel is enabled, so it comes back at boot; a stopped one is disabled. If you replace a unit with a link to a file of your own, stopping and starting the tunnel keeps the link. `config load`, a change of the mode and `router switch` write dnstm's own unit in its place; your file stays as it is.

### SOCKS Proxy (`dnstm-socks`)

Serves the built-in `socks` backend in both modes. It is dnstm itself (`dnstm socks serve`), run as the `dnstm` user on a loopback port. It reads its address and credentials from `config.json`; `/etc/dnstm/tunnels` is hidden from it.

It supports CONNECT only, and refuses destinations on the server and in private and special-purpose ranges, checked on the address it connects to. Tunnels of Shadowsocks backends with `block_private` connect out through it too. Its log does not name destinations: `journalctl -u dnstm-socks`. See [SOCKS5 Backend](CONFIGURATION.md#socks5-backend).

### Reverse Tunnels (`dnstm-reverse@<tag>`)

A [reverse tunnel](REVERSE.md) gives a restricted server a way out through another one. Both servers run a service of this name, which is dnstm itself (`dnstm reverse serve <tag>`), as the `dnstm` user. A tag cannot contain an `@`, so no tunnel's unit has such a name.

- **On the restricted server**, the service takes the streams that the tunnel's `vaydns-server` delivers, and serves a SOCKS5 proxy on loopback, with a login, since others than the server's programs may reach loopback too, such as SSH tunnel users. It belongs to the tunnel's own unit `dnstm-<tag>`: that starts it (`Wants=`), and the two stop and restart together (`PartOf=` in both). So only the tunnel's unit is enabled, and whatever acts on tunnels acts on both. Before `vaydns-server` starts, `dnstm socks check` waits until the `dnstm` user listens on the port for the streams: another program there would get the tunnel's secret.
- **On the way out**, the service runs `vaydns-client` as a child, with all resolvers of the exit, keeps 16 streams open in advance, and connects to the destinations. When it stops, it first says goodbye through the tunnel, so that a server that stands by takes over at once. Therefore the unit has `KillMode=mixed`: systemd would otherwise end `vaydns-client` first.

`vaydns-client` is installed by `reverse join`, not by `install`, at the version of `vaydns-server`.

What `reverse status` shows comes from the service, which writes `/run/dnstm-reverse@<tag>/state.json`. systemd deletes that directory when the service stops, and dnstm reads it only while the service runs. The protocol between the two sides is described in `internal/reverse/stream.go`.

### Crypto Material (per-tunnel)

Each tunnel stores its cryptographic material in `/etc/dnstm/tunnels/<tag>/`:

**Slipstream** — TLS certificates:

- `cert.pem`, `key.pem` (ECDSA P-256, 10-year validity, self-signed)
- SHA256 fingerprints for client verification

**DNSTT** — Curve25519 key pairs:

- `server.key`, `server.pub` (64-character hex strings)
- Public key for client verification

**VayDNS** — Curve25519 key pairs:

- `server.key`, `server.pub` (same format as DNSTT)
- Public key for client verification
- Supports dnstt-compatible wire format for backward compatibility (deprecated, goes away with VayDNS 0.5)

## Directory Structure

```
/etc/dnstm/
├── config.json           # Configuration (0640 root:dnstm)
├── versions.json         # Installed binary versions
├── firewalld-ports       # Ports dnstm opened in firewalld, if any
├── upgrade.json          # Upgrade steps this server has run
└── tunnels/
    └── <tag>/            # cert.pem and key.pem, or server.key and server.pub;
                          # config.json for a Shadowsocks backend

/usr/local/bin/
├── dnstm                 # CLI binary
├── slipstream-server     # Slipstream binary
├── dnstt-server          # DNSTT binary
├── vaydns-server         # VayDNS binary
├── vaydns-client         # Only on the way out of a reverse tunnel
├── ssserver              # Shadowsocks binary
└── sshtun-user           # SSH user management tool
```

## Upgrades

Servers upgrade in place. When a new dnstm needs to change what an older one set up (services, config, files), it does so in upgrade steps: each runs once, in order, and `/etc/dnstm/upgrade.json` records how many have run. `dnstm update` runs the new version's steps right after updating dnstm, and any dnstm command run as root, except `uninstall`, runs those still pending. A new install records them all as run.

Commands that change the server hold an exclusive lock on `/run/dnstm.lock` (flock, released when the process exits), so two never act on the same config at once; a second fails at once. Upgrade steps wait for it. `update` passes it to the new version it runs, through `DNSTM_LOCK_HELD=1`.

For what to do on a server, see [Upgrading](UPGRADING.md).

The steps so far:

- **The dnstm user gets its own `dnstm` group.** Servers set up where `USERGROUPS_ENAB` is `no` lacked it, so no service started.
- **Reserved tags are renamed.** A tunnel whose tag is reserved (`socks`, `dnsrouter`, `router`, `default`, `all` or `none`) becomes `<tag>-tunnel`.
- **Services are made to match the mode.**
  - In single mode, tunnels other than the active one, and the DNS router, are stopped and disabled. The active tunnel is restarted if the router held its port.
  - In multi mode, v0.7.1 never enabled the DNS router, so it was down after a reboot. Now it is enabled, so it starts at boot. If it is down while a tunnel runs or is enabled, it is also started. If every tunnel is down too, it stays down.
- **microsocks gives way to the built-in SOCKS proxy,** on the same port with the same credentials (or none).
- **Binaries that older versions installed but did not record** are added to `versions.json`, so uninstall removes them.
- **Shadowsocks tunnels are rewritten.** Their log no longer names the sites clients fail to reach. Those with `block_private` wait for the SOCKS proxy: v0.8.0 let them run while another program held the proxy's port.
- **Port 53 is opened for TCP too.** v0.8.1 opened it for UDP alone.
- **VayDNS tunnels with a client ID size of 2 accept 4 bytes too.** `-clientid-size 2` is taken out of their units; `vaydns-server` then accepts both.
- **Reverse tunnels are in the config format.** This step changes nothing. It lets older versions notice that they do not know every setting.

## Service Management

All services run under the `dnstm` system user with:

- `PrivateTmp=true`
- `ProtectSystem=strict`
- `ProtectHome=true`
- `NoNewPrivileges=true`

Services that bind port 53 (the DNS router, and the active tunnel in single mode) also get `AmbientCapabilities=CAP_NET_BIND_SERVICE`.

## Firewall Integration

Supports:

- UFW
- firewalld
- iptables (direct)

Opens port 53 UDP/TCP for DNS. Transport ports (5310+) listen on 127.0.0.1 and need no rule. If you filter loopback traffic yourself, let `127.0.0.0/8` reach the ports of VayDNS tunnels, over UDP and TCP. See [Firewall Rules](CONFIGURATION.md#firewall-rules).
