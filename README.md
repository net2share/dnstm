# DNS Tunnel Manager (dnstm)

A CLI tool to deploy and manage DNS tunnel servers on Linux. Run single tunnels or scale with the built-in DNS router for multi-tunnel setups. Configure via interactive menu, CLI commands, or config files with auto-generated certificates and keys.

## Supported Transports

| Transport      | Description                                      |
| -------------- | ------------------------------------------------ |
| **VayDNS**     | Our own DNS tunnel. Suggested for new tunnels    |
| **DNSTT**      | Classic DNS tunnel using Curve25519 keys         |
| **Slipstream** | DNS tunnel with TLS encryption                   |

## Supported Backends

| Backend         | Description                       | Transports                |
| --------------- | --------------------------------- | ------------------------- |
| **SOCKS**       | Built-in SOCKS5 proxy             | Slipstream, DNSTT, VayDNS |
| **SSH**         | Forward to local SSH server       | Slipstream, DNSTT, VayDNS |
| **Shadowsocks** | Encrypted proxy via SIP003 plugin | Slipstream only           |
| **Custom**      | Forward to any TCP address        | Slipstream, DNSTT, VayDNS |

## Features

- Two operating modes: single-tunnel and multi-tunnel (DNS router)
- Interactive menu and full CLI support
- Auto-generated TLS certificates (Slipstream) and Curve25519 keys (DNSTT, VayDNS)
- Shareable `dnst://` URLs for easy client setup (`tunnel share`)
- Firewall configuration (UFW, firewalld, iptables)
- systemd service management with security hardening
- SSH tunnel user management with sshd hardening
- Built-in SOCKS5 proxy with generated credentials that refuses private and local destinations
- Reverse tunnels: fast uploads from a restricted server, through another server with free internet access

## System Overview

In single mode, one tunnel is active:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/single-mode-dark.svg">
  <img src="docs/images/single-mode-light.svg" alt="Single mode: DNS resolvers send the queries to port 53 of your server, where the active tunnel listens. It hands the traffic to its backend, which connects to the internet.">
</picture>

In multi mode, several tunnels run at once behind a DNS router:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/multi-mode-dark.svg">
  <img src="docs/images/multi-mode-light.svg" alt="Multi mode: DNS resolvers send the queries to port 53 of your server, where the DNS router listens. It passes each query on to the tunnel of that domain. The tunnels listen on 127.0.0.1, from port 5310 on, and hand the traffic to their backends, which connect to the internet.">
</picture>

## Quick Start

### DNS Setup

Configure NS records pointing to your server:

```
ns.example.com.  IN  A   YOUR_SERVER_IP
t.example.com.   IN  NS  ns.example.com.
```

Add no AAAA record for `ns`: by default, dnstm answers over IPv4 only, and queries over IPv6 would be lost. See [DNS zone](https://github.com/net2share/vaydns/blob/main/docs/dns-setup.md#dns-zone) of VayDNS for more about these records. If your hosting provider has a firewall of its own, open port 53 there for UDP and TCP.

Choose a short, neutral name for the tunnel, like `t` here: some networks block names that hint at a tunnel or a VPN. Others let only short names through. There, only VayDNS can work, with a domain of at most 14 characters in all, such as `t.example.com`, see [Short names](docs/CLI.md#short-names).

### Concepts

- **Backend**: Where traffic goes after decapsulation (socks, ssh, shadowsocks, custom)
- **Transport**: DNS tunnel protocol (slipstream, dnstt, or vaydns)
- **Tunnel**: A transport + backend + domain combination

> **Note:** Slipstream + Shadowsocks uses SIP003 plugin mode - the shadowsocks server runs as a plugin to slipstream, providing encrypted tunneling. This requires defining a shadowsocks backend instead of using the built-in socks proxy. DNSTT and VayDNS do not support Shadowsocks backends.

### Install

```bash
curl -sSL https://raw.githubusercontent.com/net2share/dnstm/main/install.sh | sudo bash
```

The installer verifies the binary against the release's SHA-256 checksum before installing it. To upgrade a server, see [Upgrading](docs/UPGRADING.md); from v0.7.1, the update must run twice.

### Configuration Methods

#### 1. Interactive Menu

```bash
sudo dnstm
# Navigate: Tunnels → Add
```

#### 2. CLI Commands

In single mode, the default, only the active tunnel runs: the first one you add, until you change it with `router switch`. To run all of these at once, switch to multi mode first.

```bash
# Run several tunnels at once (optional)
sudo dnstm router mode multi

# Add vaydns + socks tunnel
sudo dnstm tunnel add -t vaydns-socks --transport vaydns --backend socks --domain t4.example.com

# Add slipstream + socks tunnel
sudo dnstm tunnel add -t slip-socks --transport slipstream --backend socks --domain t1.example.com

# Change the generated SOCKS5 credentials (optional)
sudo dnstm backend auth -t socks --user myuser --password mypass

# Add dnstt + ssh tunnel. Create the SSH user with: sudo dnstm ssh-users
sudo dnstm tunnel add -t dnstt-ssh --transport dnstt --backend ssh --domain t2.example.com

# Add a shadowsocks backend, then a slipstream tunnel that uses it
sudo dnstm backend add -t my-ss --type shadowsocks --password mypass123 --method aes-256-gcm
sudo dnstm tunnel add -t slip-ss --transport slipstream --backend my-ss --domain t3.example.com

# Add slipstream + custom backend (e.g., MTProto proxy)
sudo dnstm backend add -t mtproto --type custom --address 127.0.0.1:8443
sudo dnstm tunnel add -t slip-mtproto --transport slipstream --backend mtproto --domain t6.example.com
```

#### 3. Config File

```bash
sudo dnstm config load config.json
```

Example `config.json` (certs/keys auto-generated when paths are omitted):

```json
{
  "backends": [
    {
      "tag": "socks",
      "type": "socks",
      "address": "127.0.0.1:1080",
      "socks": {
        "user": "myuser",
        "password": "mypass"
      }
    },
    {
      "tag": "my-ss",
      "type": "shadowsocks",
      "shadowsocks": {
        "password": "mypass123",
        "method": "aes-256-gcm",
        "block_private": true
      }
    },
    {
      "tag": "mtproto",
      "type": "custom",
      "address": "127.0.0.1:8443"
    }
  ],
  "tunnels": [
    {
      "tag": "slip-socks",
      "transport": "slipstream",
      "backend": "socks",
      "domain": "t1.example.com",
      "port": 5310,
      "slipstream": {
        "cert": "/path/to/cert.pem",
        "key": "/path/to/key.pem"
      }
    },
    {
      "tag": "slip-ss",
      "transport": "slipstream",
      "backend": "my-ss",
      "domain": "t2.example.com",
      "port": 5311
    },
    {
      "tag": "dnstt-ssh",
      "transport": "dnstt",
      "backend": "ssh",
      "domain": "t3.example.com",
      "port": 5312,
      "dnstt": {
        "mtu": 1232
      }
    },
    {
      "tag": "vaydns-socks",
      "transport": "vaydns",
      "backend": "socks",
      "domain": "t4.example.com",
      "port": 5313,
      "vaydns": {
        "mtu": 1232,
        "idle_timeout": "10s",
        "keep_alive": "2s",
        "queue_size": 512,
        "record_type": "txt"
      }
    },
    {
      "tag": "slip-mtproto",
      "transport": "slipstream",
      "backend": "mtproto",
      "domain": "t6.example.com",
      "port": 5315
    }
  ],
  "route": {
    "mode": "multi",
    "default": "slip-socks"
  }
}
```

### Share with Client

Generate a `dnst://` URL ([dnst-url-spec](https://github.com/net2share/dnst-url-spec) v1.1) to share tunnel configuration with a client such as [dnstc](https://github.com/net2share/dnstc). dnstc does not support VayDNS tunnels or custom backends yet; see [Client Setup](docs/CLIENT.md) for those. Keep the URL private: it contains the login.

```bash
# SOCKS or Shadowsocks tunnel
sudo dnstm tunnel share -t slip-socks

# SSH tunnel (requires credentials)
sudo dnstm tunnel share -t dnstt-ssh --user tunnel-user --password secret
```

### Reverse Tunnels

The programs on a restricted server can upload fast through another server, with a SOCKS5 proxy on `127.0.0.1`. Their downloads are slow that way: for those, use a direct tunnel, with the client on the restricted server. A reverse tunnel might also help if that server cannot reach any DNS resolver itself.

```bash
# On the restricted server. It prints the command for the other server
sudo dnstm reverse add -d r.example.com

# On a server with free internet access
sudo dnstm reverse join 'dnst://...'
```

See [Reverse Tunnels](docs/REVERSE.md) for which of the two you need, how programs use the proxy, what speed to expect, and the limits.

### Common Commands

```bash
sudo dnstm router status          # View router and tunnel status
sudo dnstm tunnel list            # List all tunnels
sudo dnstm tunnel share -t <tag>  # Generate shareable client config URL
sudo dnstm tunnel logs -t <tag>   # View tunnel logs
sudo dnstm reverse list           # List the reverse tunnels, on both of their servers
sudo dnstm router logs            # View logs of the router, or of the active tunnel (single-mode)
sudo dnstm update                 # List available updates
sudo dnstm update --force         # Install them
sudo dnstm uninstall --force      # Remove all components
```

See [CLI Reference](docs/CLI.md) for all available flags and options.

## Operating Modes

### Single-Tunnel Mode (Default)

One tunnel active at a time. The active transport binds directly to port 53.

```bash
sudo dnstm router mode single
sudo dnstm router switch -t <tag>
```

### Multi-Tunnel Mode

All tunnels run simultaneously. DNS router handles domain-based routing.

Each query goes through the router first.

```bash
sudo dnstm router mode multi
```

## Documentation

- [Architecture](docs/ARCHITECTURE.md) - System design and operating modes
- [CLI Reference](docs/CLI.md) - Complete command reference
- [Configuration](docs/CONFIGURATION.md) - Configuration files and options
- [Client Setup](docs/CLIENT.md) - Client-side connection guides
- [Reverse Tunnels](docs/REVERSE.md) - Fast uploads from a restricted server, and when a direct tunnel is better
- [Upgrading](docs/UPGRADING.md) - Upgrading a server, also from v0.7.1
- [Development](docs/DEVELOPMENT.md) - Action-based architecture and adding commands
- [Testing](docs/TESTING.md) - Testing guide and remote test setup

## Requirements

- Linux (Debian/Ubuntu, RHEL/CentOS/Fedora) on amd64 or arm64. On 386 and armv7 (ARMv7 with VFPv3), only VayDNS is offered: Slipstream and DNSTT have no server builds there, and Shadowsocks backends, which need Slipstream, are not offered either
- For Slipstream tunnels: glibc 2.28 or later (Debian 10, Ubuntu 20.04, RHEL 8 or newer)
- Root access
- systemd
- Domain with NS records pointing to your server

## Building from Source

Requires Go 1.26 or later.

```bash
git clone https://github.com/net2share/dnstm.git
cd dnstm
go build -o dnstm .
```

## License

[MIT](LICENSE)
