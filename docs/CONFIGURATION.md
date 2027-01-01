# Configuration

## Main Configuration

**Path**: `/etc/dnstm/config.json`

```json
{
  "listen": {
    "address": "0.0.0.0:53"
  },
  "proxy": {
    "port": 1080
  },
  "backends": [
    {
      "tag": "socks",
      "type": "socks",
      "address": "127.0.0.1:1080"
    },
    {
      "tag": "ssh",
      "type": "ssh",
      "address": "127.0.0.1:22"
    },
    {
      "tag": "ss-primary",
      "type": "shadowsocks",
      "shadowsocks": {
        "password": "generated-password",
        "method": "aes-256-gcm",
        "block_private": true
      }
    }
  ],
  "tunnels": [
    {
      "tag": "tunnel-1",
      "enabled": true,
      "transport": "slipstream",
      "backend": "ss-primary",
      "domain": "t1.example.com",
      "port": 5310,
      "slipstream": {
        "cert": "/etc/dnstm/tunnels/tunnel-1/cert.pem",
        "key": "/etc/dnstm/tunnels/tunnel-1/key.pem"
      }
    },
    {
      "tag": "tunnel-2",
      "enabled": true,
      "transport": "dnstt",
      "backend": "socks",
      "domain": "t2.example.com",
      "port": 5311,
      "dnstt": {
        "mtu": 1232,
        "private_key": "/etc/dnstm/tunnels/tunnel-2/server.key"
      }
    }
  ],
  "route": {
    "mode": "single",
    "active": "tunnel-1",
    "default": "tunnel-1"
  }
}
```

### General Fields

| Field               | Default      | Description                                                                                                     |
| ------------------- | ------------ | --------------------------------------------------------------------------------------------------------------- |
| `listen.address`    | `0.0.0.0:53` | Where the DNS router listens in multi mode; see [Route Configuration](#route-configuration)                     |
| `proxy.port`        | (none)       | Port for the built-in SOCKS proxy when the config has no `socks` backend. Otherwise the backend's `address` counts |
| `tunnels[].enabled` | `true`       | Whether the tunnel runs in multi mode. `tunnel start`, `tunnel stop` and mode switches set it                   |
| `tunnels[].port`    | (assigned)   | Local port the tunnel listens on in multi mode: 1024 to 65535, and different for each tunnel                    |

### Tags

`tunnel add`, `backend add`, `reverse add` and `reverse join` accept tags of 3 to 63 characters: lowercase letters, digits and single hyphens, starting with a letter. They lowercase the tag and turn underscores into hyphens. `socks`, `dnsrouter`, `router`, `default`, `all` and `none` are reserved.

A loaded config may also use uppercase letters and underscores, and tags of any length up to 200 characters for tunnels. There the reserved tags are refused only for tunnels and exits: `socks` is the built-in backend's tag.

## Backend Types

### SOCKS5 Backend

Forward traffic to a SOCKS5 proxy. The built-in `socks` backend is served by dnstm itself (the `dnstm-socks` service, `dnstm socks serve`), which reads its address and credentials from this file; `/etc/dnstm/tunnels` is hidden from it. It allows only CONNECT and refuses destinations on the server and in private and special-purpose ranges (loopback, link-local and cloud metadata, RFC 1918, CGNAT, ULA, non-global IPv6 and similar), checked on the address it connects to. A connection with no data either way for 10 minutes is closed. Install picks a free loopback port and generates a user and password:

```json
{
  "tag": "socks",
  "type": "socks",
  "address": "127.0.0.1:1080",
  "socks": {
    "user": "dnstm",
    "password": "generated-password"
  }
}
```

Without `socks`, the proxy needs no authentication. It listens only on loopback, but everyone who can use a tunnel to it then gets to the internet through your server. With a Slipstream tunnel, knowing its domain is enough. A config loaded without a `socks` backend keeps the server's current one, credentials included.

Authentication can also be configured via CLI: `dnstm backend auth -t socks --user myuser --password mypass`, or turned off with `--disable`. User and password are at most 255 bytes each. The config file is readable only by root and the `dnstm` group (mode 0640), since it holds these credentials.

### SSH Backend

Forward traffic to an SSH server. Create its users with `sudo dnstm ssh-users`, see [SSH Users](CLI.md#ssh-users). Unlike clients of the SOCKS5 proxy, they can connect to everything that the server can reach, also to services on its `127.0.0.1` and in its private network.

If root can log in to this server with a password, an SSH key is safer. Once root can log in with one, set `PermitRootLogin` to `prohibit-password`, also in the files in `/etc/ssh/sshd_config.d`, because those count first, and reload sshd.

```json
{
  "tag": "ssh",
  "type": "ssh",
  "address": "127.0.0.1:22"
}
```

### Shadowsocks Backend

Use Shadowsocks encryption (Slipstream only, via SIP003 plugin).

```json
{
  "tag": "ss-primary",
  "type": "shadowsocks",
  "shadowsocks": {
    "password": "your-password",
    "method": "aes-256-gcm",
    "block_private": true
  }
}
```

With `block_private`, the tunnels connect out through the built-in SOCKS proxy, which refuses destinations on the server and in private ranges (see above). `dnstm backend add` sets it. Without it, as in backends from before v0.8.0, clients can reach services on the server that listen only on loopback.

To change it for an existing backend, export the config, edit it and load it with `dnstm config load`. Clients need no change.

What it needs:

- ssserver 1.25.0 or newer.
- The `dnstm-socks` service, which starts with the tunnel. `dnstm backend status` says whether it runs. Its limits apply to these tunnels too, such as the 10 idle minutes.
- After editing the SOCKS credentials in the config file by hand, `dnstm config load`: the tunnels use a login derived from them.

If another program holds the proxy's port:

- When you start or restart the tunnel with dnstm, dnstm reports it and stops the tunnel.
- From v0.8.1 on, the tunnel also checks before each start, also at boot, that the proxy holds its port. Until it does, the tunnel does not run, and systemd retries it every few seconds. The tunnel also stops and restarts with the proxy: after `systemctl stop dnstm-socks`, start both again.
- v0.8.0 checks nothing at boot or later, so keep other programs off that port.

Supported methods:

- `aes-256-gcm` (recommended)
- `aes-128-gcm`
- `chacha20-ietf-poly1305`

By default, `ssserver` would log the site for every connection that fails. dnstm turns that part of its log off, and with it the messages about failed logins. When a client cannot connect, or to look for another problem, turn it on for a while: run `systemctl edit dnstm-<tag>`, add the lines below and restart the tunnel. Remove them afterwards with `systemctl revert dnstm-<tag>`, which removes all your changes to that unit, and another restart:

```ini
[Service]
Environment=RUST_LOG=info
```

### Custom Backend

Forward traffic to any custom address.

```json
{
  "tag": "web-server",
  "type": "custom",
  "address": "192.168.1.100:8080"
}
```

### Reverse Backend

The way out of a [reverse tunnel](REVERSE.md), on the restricted server. `dnstm reverse add` creates it together with its tunnel.

```json
{
  "tag": "way-out",
  "type": "reverse",
  "address": "127.0.0.1:41873",
  "reverse": {
    "secret": "64 hex digits",
    "proxy": "127.0.0.1:1080",
    "user": "generated-user",
    "password": "generated-password"
  }
}
```

| Field            | Description                                                                                     |
| ---------------- | ----------------------------------------------------------------------------------------------- |
| `address`        | Loopback address where the tunnel delivers the connections that the other server has opened     |
| `reverse.secret` | What the other server must know to be the way out: 32 random bytes in hex. It is part of the link |
| `reverse.proxy`  | Loopback address of the SOCKS5 proxy for the programs on this server                            |
| `reverse.user`, `reverse.password` | The proxy's login, at most 255 bytes each. Without both, it needs none: then everybody who can connect to 127.0.0.1 on this server, such as SSH tunnel users, gets out through the other one |

It needs a VayDNS tunnel without `dnstt_compat` and `clientid_size`, and each reverse backend can have only one tunnel.

## Exits

`exits` lists the reverse tunnels for which this server is the way out. `dnstm reverse join` adds them.

```json
{
  "exits": [
    {
      "tag": "way-out",
      "enabled": true,
      "domain": "r.example.com",
      "pubkey": "64 hex digits",
      "secret": "64 hex digits",
      "resolvers": ["8.8.8.8", "tls://1.1.1.1"]
    }
  ]
}
```

| Field           | Default              | Description                                                                                       |
| --------------- | -------------------- | ------------------------------------------------------------------------------------------------- |
| `tag`           | (required)           | Tag. It must differ from the tags of this server's own reverse tunnels                            |
| `enabled`       | `true`               | Whether it runs. `reverse start` and `reverse stop` set it. The operating mode does not matter    |
| `domain`        | (required)           | The tunnel's domain                                                                               |
| `pubkey`        | (required)           | The tunnel's public key                                                                           |
| `secret`        | (required)           | `reverse.secret` of the other server                                                              |
| `resolvers`     | `8.8.8.8`, `1.1.1.1` | Used together: addresses with or without a port (UDP), `tcp://`, `tls://` or `https://` URLs. `reverse join` takes at most 5 |
| `max_qname_len` | 253                  | Longest DNS name to send (60-253). Longer names carry more data                                   |
| `record_type`   | `txt`                | As in the tunnel                                                                                  |
| `idle_timeout`  | `10s`                | As in the tunnel                                                                                  |
| `keep_alive`    | `2s`                 | As in the tunnel                                                                                  |

## Transport Types

### Slipstream

DNS tunnel with TLS encryption.

```json
{
  "tag": "my-tunnel",
  "transport": "slipstream",
  "backend": "ss-primary",
  "domain": "t.example.com",
  "port": 5310,
  "slipstream": {
    "cert": "/etc/dnstm/tunnels/my-tunnel/cert.pem",
    "key": "/etc/dnstm/tunnels/my-tunnel/key.pem"
  }
}
```

Slipstream supports all backend types including Shadowsocks.

### DNSTT

Classic DNS tunnel using Curve25519 keys.

```json
{
  "tag": "my-tunnel",
  "transport": "dnstt",
  "backend": "socks",
  "domain": "t.example.com",
  "port": 5311,
  "dnstt": {
    "mtu": 1232,
    "private_key": "/etc/dnstm/tunnels/my-tunnel/server.key"
  }
}
```

**Note:** DNSTT does not support the `shadowsocks` backend type.

The domain can have at most 101 characters: with a longer one, `dnstt-client` does not start.

### VayDNS

Our own DNS tunnel, suggested for new tunnels. It uses Curve25519 keys.

```json
{
  "tag": "my-tunnel",
  "transport": "vaydns",
  "backend": "socks",
  "domain": "t.example.com",
  "port": 5312,
  "vaydns": {
    "mtu": 1232,
    "private_key": "/etc/dnstm/tunnels/my-tunnel/server.key",
    "idle_timeout": "10s",
    "keep_alive": "2s",
    "queue_size": 512
  }
}
```

**VayDNS configuration fields:**

| Field             | Type   | Default                              | Description                                                                                                  |
| ----------------- | ------ | ------------------------------------ | ------------------------------------------------------------------------------------------------------------ |
| `mtu`             | int    | 1232                                 | MTU size (512-1400; at least 730 with the record type `a`)                                                   |
| `private_key`     | string | (auto-generated)                     | Path to Curve25519 private key                                                                               |
| `idle_timeout`    | string | `10s` (native) / `2m` (dnstt-compat) | Connection idle timeout                                                                                      |
| `keep_alive`      | string | `2s` (native) / `10s` (dnstt-compat) | Keepalive interval (must be < idle_timeout)                                                                  |
| `fallback`        | string | (empty)                              | UDP endpoint for non-DNS packets. Only in single mode: in multi mode, the DNS router drops them                                                                             |
| `dnstt_compat`    | bool   | false                                | Deprecated, see below: dnstt-compatible wire format (8-byte client IDs)                                       |
| `clientid_size`   | int    | (empty)                              | Deprecated, see below: client ID size in bytes that every client must use. Empty or 2: clients can use 2 or 4. The longest depends on the domain (not allowed with dnstt_compat, which uses 8) |
| `queue_size`      | int    | 512                                  | Packet queue size (min 32; below 256, fast downloads get much slower; above 131071, set kcp_window_size too) |
| `kcp_window_size` | int    | 0                                    | KCP window size (0 = queue_size/2, must be ≤ queue_size and at most 65535). See [KCP Window](#kcp-window)     |
| `queue_overflow`  | string | `drop`                               | Queue overflow strategy: `drop` or `block`                                                                   |
| `log_level`       | string | `info`                               | Server log level: `debug`, `info`, `warning`, `error`                                                        |
| `record_type`     | string | `txt`                                | DNS record type that share links give to clients: `txt`, `cname`, `a`, `aaaa`, `mx`, `ns`, `srv` (must be `txt` when dnstt_compat is enabled). With `a`, the server answers only this one, otherwise all. With `cname`, `mx`, `ns` and `srv`, the domain can have at most 118 characters |

**Note:** VayDNS does not support the `shadowsocks` backend type.

#### KCP Window

`kcp_window_size` limits how many packets of a download can wait at the server in front of new data. Keep the default, half of `queue_size` and so 256. VayDNS v0.4.0 recommended 64 for websites that load slowly beside a download. If you have set 64 or 128 for that, remove it: with vaydns-server v0.4.1 or later, it no longer helps if there are few queries per second, and on a fast path, 64 halves the speed of downloads and 128 makes them 9 to 16 % slower. See [Websites load slowly beside a download](https://github.com/net2share/vaydns/blob/main/docs/tuning.md#websites-load-slowly-beside-a-download) of VayDNS.

`tunnel add`, `config load` and `config validate` name the tunnels with a smaller window, and so does `dnstm update` when it installs a new vaydns-server. To change one, use `config export`, remove `kcp_window_size` from its `vaydns` block, and also a `queue_size` below 256, and load the config with `config load`. The clients need no change.

#### Deprecated VayDNS Settings

These still work, but the menu does not offer them any more, and `tunnel add`, `config load` and `config validate` warn about them:

- **`dnstt_compat`** goes away with VayDNS 0.5. Change the config with `config export` and `config load`:
  - If clients use `dnstt-client`, change the tunnel's `transport` to `dnstt`, rename its `vaydns` block to `dnstt`, and keep only `mtu` and `private_key` in it. If the tag and the domain stay the same, it keeps its key, and neither these clients nor `vaydns-client` with `-dnstt-compat` need a change.
  - If all clients use `vaydns-client`, remove `dnstt_compat`, and also `idle_timeout` and `keep_alive`, which hold the values for dnstt. Leave out `-dnstt-compat` at the clients at the same time, and any `-idle-timeout` and `-keepalive`. With `-max-qname-len 253`, uploads stay as fast as before; with a domain of more than 54 characters, clients need it to connect.
- **`clientid_size`** will be ignored by VayDNS 0.5. If it is 4, as v0.8.1 and v0.8.2 set it for every new tunnel, you can remove it with vaydns-server v0.3.0 or later: the clients keep working, and those with 2 bytes can connect too. Keep it if hundreds of people with a `vaydns-client` before v0.3.0 use the tunnel, see [Tunnel Add Flags](CLI.md#tunnel-add-flags). Keep another size as long as clients set it.

The log of a tunnel can name one more option, `-record-type`: if `record_type` is `a`, and for tunnels with another type than `txt` from before v0.9.0, until the next `config load`, `router switch` or change of the mode. You need not change anything.

## Transport-Backend Compatibility

| Transport  | socks | ssh | shadowsocks | custom | reverse |
| ---------- | ----- | --- | ----------- | ------ | ------- |
| slipstream | ✓     | ✓   | ✓           | ✓      | ✗       |
| dnstt      | ✓     | ✓   | ✗           | ✓      | ✗       |
| vaydns     | ✓     | ✓   | ✗           | ✓      | ✓       |

## Route Configuration

```json
{
  "route": {
    "mode": "single",
    "active": "tunnel-1",
    "default": "tunnel-1"
  }
}
```

| Field     | Description                                                                            |
| --------- | -------------------------------------------------------------------------------------- |
| `mode`    | Operating mode: `single` or `multi`                                                    |
| `active`  | Active tunnel tag (single mode only)                                                   |
| `default` | Tunnel marked as the default in status and list output (multi mode); it routes nothing |

In multi mode, the DNS router forwards queries for the enabled tunnels' domains and refuses the others.

`listen.address` is where the DNS router listens in multi mode (`0.0.0.0` means the server's external IP). In single mode the active tunnel binds port 53 on the external IP itself, and `listen.address` is not used. If the server's IP changes, `dnstm router restart` moves the active tunnel to the new one.

To answer over IPv6 too, use multi mode with `[::]:53`, which takes port 53 on every address. That fails while another program, such as systemd-resolved, holds port 53 on any of them; give one address instead, such as `[2001:db8::1]:53`, to listen only there. Use `[::]:53` only on a server with one IPv4 and one IPv6 address: with more, replies can leave from another address than the one asked, and resolvers drop those.

The external IP is the first public IPv4 address on the server's interfaces that are up, in the order `ip addr` lists them. A server without one (such as a cloud server behind 1:1 NAT) uses its first private address: RFC 1918, link-local or CGNAT (`100.64.0.0/10`, also used by Tailscale). If a CGNAT address is among them, the first address on the default route's interface is used instead, or without a default route, the first CGNAT address.

Keys dnstm has no setting for are ignored; `config validate` and `config load` list them as a warning, so a misspelt key is noticed.

## Directory Structure

```
/etc/dnstm/
├── config.json           # Main configuration (JSON)
├── versions.json         # Installed binary versions
├── upgrade.json          # Upgrade steps this server has run
├── firewalld-ports       # Ports dnstm opened in firewalld, if any
└── tunnels/              # Per-tunnel directories
    └── <tag>/
        ├── cert.pem      # TLS certificate (Slipstream)
        ├── key.pem       # TLS private key (Slipstream)
        ├── server.key    # Curve25519 private key (DNSTT, VayDNS)
        ├── server.pub    # Curve25519 public key (DNSTT, VayDNS)
        └── config.json   # Shadowsocks config for SIP003
```

## Certificates (Slipstream)

**Location**: `/etc/dnstm/tunnels/<tag>/cert.pem` and `key.pem`

Properties:

- ECDSA P-256 algorithm
- 10-year validity
- Self-signed
- Auto-generated per tunnel if not provided

View fingerprint:

```bash
dnstm tunnel status -t <tag>
```

## Keys (DNSTT, VayDNS)

**Location**: `/etc/dnstm/tunnels/<tag>/server.key` and `server.pub`

Auto-generated per tunnel if not provided. Both DNSTT and VayDNS use Curve25519 key pairs.

View public key:

```bash
dnstm tunnel status -t <tag>
```

## Port Allocation

Ports auto-allocated starting from 5310:

- First tunnel: 5310
- Second tunnel: 5311
- etc.

Port 53 is used by:

- Active transport (single-mode, binds directly)
- DNS router (multi-mode)

## User and Permissions

Services run as `dnstm` system user:

- UID: auto-allocated
- Home directory: not created
- Shell: `/usr/sbin/nologin`

Directory permissions:

- `/etc/dnstm/` - 755
- `/etc/dnstm/tunnels/` - 750
- `/etc/dnstm/tunnels/<tag>/` - 750

## Firewall Rules

dnstm opens port 53 (UDP and TCP) in the active firewall on install, on every router start (in multi mode also when a tunnel is added or started) and on mode switches. A rule that already opens the port to everyone is left as it is; dnstm warns about a ufw `limit` rule, which slows tunnels down. Uninstall removes the rules dnstm added and prints the commands for other such rules. It adds nothing else: no NAT rules and no firewall reloads.

### UFW

```bash
ufw allow 53/udp comment dnstm
ufw allow 53/tcp comment dnstm
```

An installed but inactive ufw gets these rules too (next to the iptables rules below), so enabling ufw later keeps port 53 open.

### firewalld

Applied to both the runtime and the permanent configuration:

```bash
firewall-cmd --add-port=53/udp --add-port=53/tcp
firewall-cmd --permanent --add-port=53/udp --add-port=53/tcp
```

firewalld has no comments, so dnstm lists the ports it added in `/etc/dnstm/firewalld-ports`.

### iptables

Inserted once for IPv4, and for IPv6 when the host has it, marked with the comment `dnstm`. They are saved only when they change, and only where the host already persists rules (`netfilter-persistent` or `/etc/sysconfig/iptables`):

```bash
iptables -I INPUT -p udp --dport 53 -m comment --comment dnstm -j ACCEPT
iptables -I INPUT -p tcp --dport 53 -m comment --comment dnstm -j ACCEPT
```

`netfilter-persistent save` stores the whole live ruleset, so rules other tools added since the last save (Docker, fail2ban) are saved with dnstm's. A failed save is reported as a warning.

## Binaries

Transport binaries are stored in `/usr/local/bin/`:

- `dnstm` - CLI tool
- `slipstream-server` - Slipstream transport
- `dnstt-server` - DNSTT transport
- `vaydns-server` - VayDNS transport
- `vaydns-client` - only on a server that is the way out of a reverse tunnel
- `ssserver` - Shadowsocks server
- `sshtun-user` - SSH user management tool

## Config Management Commands

```bash
# Export current config to file
dnstm config export -o backup.json

# Validate a config file
dnstm config validate backup.json

# Load config from file
dnstm config load backup.json
```

## Loading Configuration from File

The `config load` command provides a quick way to deploy a complete configuration.

**Prerequisites:** Run `dnstm install` first to set up the system user, directories, and services.

### Behavior

Loading replaces the running setup with the file's configuration:

1. **Validation**: Defaults are applied and the config is validated. User-provided key files must exist and be readable by the dnstm user. Nothing on the system changes if this fails.
2. **Crypto material**: dnstm manages `server.key` (DNSTT/VayDNS) or `cert.pem` and `key.pem` (Slipstream) in `/etc/dnstm/tunnels/<tag>/`.
   - Existing keys there are reused, so clients of tunnels that keep their tag keep working. An existing private key is never overwritten.
   - Missing keys are generated (for example, when loading on another server).
   - Any other path is user-provided: it is used as-is and never created or replaced. It is deleted only if it lies inside the key directory of a tunnel removed from the config (see Cleanup).
3. **Services**: Units of tunnels not in the file are removed, the config and units are written, and the router and the enabled exits are started. A file with `exits` first installs `vaydns-client`, if it is missing or too old.
4. **Rollback**: If applying fails, or a service (including the SOCKS proxy, if it was running before) does not stay running for a few seconds after starting, the previous config file, unit files, generated tunnel files and service states are restored, and the restored services are checked. An interrupt (Ctrl-C, SIGTERM) or a dropped terminal during this phase takes effect only after the load has finished and reported its result.
5. **Cleanup**: After a successful load, key directories of tunnels removed from the config are deleted, unless a configured tunnel still uses a file in them.
6. **Output**: Displays connection info (fingerprints/public keys) and file paths

A reverse tunnel loaded on another server gets a new key there, so its link changes: the other side must join again.

To rotate a tunnel's keys, remove the tunnel and add it again.

### Example Workflow

```bash
# 1. Install dnstm
dnstm install --mode multi

# 2. Load config (tunnels start immediately)
dnstm config load config.json
```

### Example Config (No Cert/Key Paths)

When cert/key paths are omitted, they are auto-generated:

```json
{
  "tunnels": [
    {
      "tag": "my-slip",
      "transport": "slipstream",
      "backend": "socks",
      "domain": "t1.example.com",
      "port": 5310
    },
    {
      "tag": "my-vaydns",
      "transport": "vaydns",
      "backend": "socks",
      "domain": "t2.example.com",
      "port": 5311,
      "vaydns": {
        "mtu": 1232,
        "idle_timeout": "15s",
        "keep_alive": "3s"
      }
    }
  ],
  "route": {
    "mode": "multi"
  }
}
```

### Example Config (With Existing Certs)

Provide paths to use existing certificates:

```json
{
  "tunnels": [
    {
      "tag": "my-slip",
      "transport": "slipstream",
      "backend": "socks",
      "domain": "t.example.com",
      "port": 5310,
      "slipstream": {
        "cert": "/path/to/cert.pem",
        "key": "/path/to/key.pem"
      }
    }
  ],
  "route": {
    "mode": "multi"
  }
}
```

**Note:** Both `cert` and `key` must be provided together. Files must be readable by the dnstm user.

### Example Config (With SOCKS5 Authentication)

Enable username/password authentication on the built-in SOCKS5 proxy:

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
    }
  ],
  "tunnels": [
    {
      "tag": "my-slip",
      "transport": "slipstream",
      "backend": "socks",
      "domain": "t.example.com",
      "port": 5310
    }
  ],
  "route": {
    "mode": "multi"
  }
}
```

The SOCKS5 credentials take effect when `config load` restarts the SOCKS proxy, and are included in generated `dnst://` share URLs.
