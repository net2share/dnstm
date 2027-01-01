# CLI Reference

All commands except `config validate` require root privileges (`sudo`).

## Interactive Menu

Run without arguments for the interactive menu:

```bash
sudo dnstm
```

Every other command runs without prompts, except `ssh-users`, which opens the interactive SSH user manager. Group commands (`dnstm tunnel`, `dnstm reverse`, `dnstm backend`, `dnstm router`, `dnstm config`) list their subcommands. A mistyped subcommand, or an argument a command does not take (such as a tag without `--tag`), is an error. A boolean flag on its own means true; it also takes `true` or `false`, as in `--force false`, `--force=false` or `-f false`. Commands that remove things (`tunnel remove`, `reverse remove`, `backend remove`, `uninstall`) need `--force`. `update` without `--force` only lists the available updates.

A missing required flag or argument is an error.

Commands that change the server run one at a time: tunnel and backend add and remove, `backend auth`, tunnel start, stop and restart, reverse add, join, start, stop and remove, the router commands, changing the mode, `config load`, install, uninstall and update. While one runs, another fails at once with "another dnstm command is changing this server". The menu takes the lock once an action's choices are made, so prompts inside the action (tunnel add's, the update confirm) run under it, and releases it at the result screen. Commands that only look always run: `list`, `status`, `logs`, `share`, `config export`, showing the mode, and `update` without `--force` or with `--check`.

Tags given with `-t` or `--backend` match ignoring case, so `-t MyTunnel` finds `mytunnel`. If several tags differ from the one given only in case (possible in a loaded config), the exact tag is needed. `tunnel add` and `backend add` lowercase new tags, and refuse one that differs from an existing tag only in case.

## Install Command

Install all components and configure the system.

```bash
dnstm install                              # Install (single-tunnel mode)
dnstm install --mode multi                 # Install in multi-tunnel mode
dnstm install --force                      # Reinstall, keeping the current mode
dnstm install --force --mode multi         # Reinstall and switch to multi-tunnel mode
dnstm install --force --redownload         # Reinstall and replace every binary
```

| Flag            | Description                                                                                       |
| --------------- | ------------------------------------------------------------------------------------------------- |
| `--force`, `-f` | Reinstall over an existing install                                                                |
| `--mode`, `-m`  | Operating mode: `single` (default for a new install) or `multi`. A reinstall keeps the current mode; a different `--mode` switches it, as `dnstm router mode` does |
| `--redownload`  | Download every transport binary and sshtun-user again at the versions this dnstm pins, replacing those in `/usr/local/bin`, broken ones and builds of your own alike. Then restart the running tunnels, which disconnects their clients for a moment |

`--force` keeps the binaries that are there, whatever their version, so a build of your own survives. If one is broken, add `--redownload`. Each file is replaced only once its download is verified. If the download of a transport binary fails or you interrupt it, the tunnels are not restarted; run the command again.

This command:

- Creates the dnstm system user
- Initializes router configuration and directories
- Sets operating mode (single or multi)
- Creates default backends (socks, ssh)
- Creates DNS router service
- Downloads and installs transport binaries
- Starts the built-in SOCKS5 proxy (`dnstm-socks`) with a generated user and password
- Configures firewall rules (port 53 UDP/TCP)
- Warns if another program holds port 53, which tunnels need

Running `dnstm install` again after an install that failed or was interrupted part way finishes it, keeping the configuration and mode. `dnstm update` says so when an install did not finish.

**Note:** Other commands need dnstm installed first. While a transport binary is missing, the commands that run tunnels are refused (`tunnel add`, `start` and `restart`, `reverse add`, `join` and `start`, `router start`, `restart` and `switch`, changing the mode, `config load`); the others run. `dnstm install` or `dnstm update --force` puts the binary back. The menu shows everything too, refusing the same actions, and offers Install at the top.

## Router Commands

Manage the DNS tunnel router.

```bash
dnstm router status                        # Show router status
dnstm router start                         # Start (or restart) all tunnels
dnstm router restart                       # Same as start
dnstm router stop                          # Stop all tunnels
dnstm router logs [-n lines]               # Show DNS router logs; in single mode, the active tunnel's
dnstm router mode [single|multi]           # Show or switch mode
dnstm router switch -t <tag>               # Switch active tunnel (single mode)
```

## Tunnel Commands

Manage DNS tunnels.

```bash
dnstm tunnel list                          # List all tunnels
dnstm tunnel add [flags]                   # Add new tunnel
dnstm tunnel remove -t <tag> --force       # Remove tunnel
dnstm tunnel start -t <tag>               # Start tunnel
dnstm tunnel stop -t <tag>                # Stop tunnel
dnstm tunnel restart -t <tag>             # Restart tunnel
dnstm tunnel logs -t <tag> [-n lines]     # Show tunnel logs
dnstm tunnel status -t <tag>              # Show tunnel status with cert/key info
dnstm tunnel share -t <tag> [flags]       # Generate shareable dnst:// URL
```

`tunnel list`, `tunnel status`, `router status` and `backend status` call a tunnel "Failing" if it keeps crashing or systemd gave up on it, and "Stopped" if it is just not running. Up to v0.8.1, one that keeps crashing was "Stopped", or "Running" while its program was alive.

`tunnel start` starts only the tunnel named. In multi mode, `tunnel add`, `start` and `restart` name the other tunnels that should run but do not, as after `router stop`; `router start` starts them.

`tunnel add`, `start` and `restart` wait a few seconds after starting the tunnel and fail, naming the unit to check with `journalctl`, if it does not stay running (for example, port 53 is in use or a key is unreadable). If another program holds port 53, they name it, as `router start` and `config load` do. systemd keeps retrying such a tunnel until it is fixed or stopped. In multi mode, `tunnel add` and `start` also start the DNS router (or restart it, so it picks up the routes) and check it the same way. `tunnel restart` does that only if the router is down; one that you disabled in systemd stays off.

### Tunnel Add Flags

```bash
dnstm tunnel add -t my-tunnel \
  --transport slipstream \
  --backend ss-primary \
  --domain t.example.com
```

| Flag                | Description                                                        |
| ------------------- | ------------------------------------------------------------------ |
| `--tag`, `-t`       | Tunnel tag (auto-generated if omitted; see [Tags](CONFIGURATION.md#tags)) |
| `--transport`       | Transport type: `slipstream`, `dnstt`, or `vaydns`                 |
| `--backend`, `-b`   | Backend tag to forward traffic to                                  |
| `--domain`, `-d`    | Domain whose NS record points to this server; for networks with a limit, see [Short Names](#short-names) |
| `--port`, `-p`      | Local port the tunnel listens on in multi mode (assigned if omitted) |
| `--mtu`             | DNSTT and VayDNS: MTU (512-1400, default: 1232; at least 730 with `--record-type a`) |
| `--dnstt-compat`    | VayDNS: dnstt-compatible wire format; [deprecated](CONFIGURATION.md#deprecated-vaydns-settings) |
| `--clientid-size`   | VayDNS: client ID size in bytes (default: 2 or 4; see below); [deprecated](CONFIGURATION.md#deprecated-vaydns-settings) |
| `--idle-timeout`    | VayDNS: idle timeout duration (default: 10s, 2m with dnstt-compat) |
| `--keepalive`       | VayDNS: keepalive interval (default: 2s, 10s with dnstt-compat)    |
| `--fallback`        | VayDNS: UDP fallback endpoint for non-DNS packets. Only in single mode: in multi mode, the DNS router drops them |
| `--queue-size`      | VayDNS: packet queue size (min 32, default: 512); below 256, fast downloads get much slower |
| `--kcp-window-size` | VayDNS: KCP window size (max 65535, default: queue_size/2); below 128, [fast downloads get much slower](CONFIGURATION.md#kcp-window) |
| `--queue-overflow`  | VayDNS: queue overflow strategy (`drop` or `block`)                |
| `--log-level`       | VayDNS: server log level (debug, info, warning, error)             |
| `--record-type`     | VayDNS: DNS record type that share links give to clients (txt, cname, a, aaaa, mx, ns, srv). With `a`, the server answers only this one, otherwise all |

An option of another transport, such as `--queue-size` with `--transport dnstt`, is an error.

The longest client ID depends on the domain, since both share a DNS name: 120 bytes for `t.example.com`, less for a longer domain. dnstm refuses one that no client can use. The same goes for a KCP window over 65535, also when it comes from the default of half the queue.

Without `--clientid-size`, clients can use 2 or 4 bytes, and need no `-clientid-size`: vaydns-client uses 4, or 2 if a query has little room for data, and before v0.3.0 always 2. The same goes for `--clientid-size 2`. With another size, every client needs the same `-clientid-size`. For a tunnel with hundreds of clients, `--clientid-size 4` is better: two clients with the same ID interrupt each other, which happens now and then with 2 bytes.

With vaydns-client's default `-max-qname-len` of 101, only about 27 bytes fit, and the domain can have up to 51 characters with 4 bytes and 54 with 2. Clients of a longer one need a higher `-max-qname-len`, and many resolvers drop such long names.

With DNSTT, the domain can have at most 101 characters, since `dnstt-client` does not start with a longer one. The menu refuses that, and `tunnel add` warns.

In the menu, Tunnels → Add asks for the VayDNS settings, except the deprecated ones. It asks for `--fallback`, `--kcp-window-size`, `--queue-overflow` and `--log-level` only if you answer Yes to "Advanced options?" (default No); otherwise they keep vaydns-server's defaults.

#### Short Names

Some networks let only names of about 60 characters through. Clients of VayDNS need `-max-qname-len 61` there, and the domain can have at most 14 characters and 4 labels, or 11 characters with a client ID size of 4, which tunnels from v0.8.1 and v0.8.2 have. It does not work with `--dnstt-compat`. Downloads work, but uploads are very slow. See [Resolvers that take only short names](https://github.com/net2share/vaydns/blob/main/docs/resolvers.md#resolvers-that-take-only-short-names) of VayDNS.

### Tunnel Share Flags

Generate a `dnst://` URL containing all connection info needed by the client (dnstc), as defined by the [dnst:// URL specification](https://github.com/net2share/dnst-url-spec) v1.1. By default it prints the base64-JSON form, which keeps the domain and settings out of plain sight; `--readable` prints the human-readable form (`dnst://<domain>/<transport>/<backend>?<params>#<tag>`). The menu shows both.

Anyone who has the URL can use the tunnel, and it contains the password or key, in the base64 form too. Send it only to people who may use the tunnel.

```bash
# Share a SOCKS/Shadowsocks tunnel
dnstm tunnel share -t slip-socks

# Share an SSH tunnel (requires credentials)
dnstm tunnel share -t dnstt-ssh --user tunnel-user --password secret

# Share with SSH key authentication
dnstm tunnel share -t dnstt-ssh --user tunnel-user --key /root/.ssh/client_key

# Skip embedding certificate (Slipstream only)
dnstm tunnel share -t slip-socks --no-cert

# Human-readable form
dnstm tunnel share -t slip-socks --readable
```

| Flag          | Description                                       |
| ------------- | ------------------------------------------------- |
| `--tag`, `-t` | Tunnel tag                                        |
| `--user`      | SSH username (required for SSH backend)           |
| `--password`  | SSH password (required if no key, SSH backend)    |
| `--password-stdin` | Read the SSH password from standard input    |
| `--key`       | Path to SSH private key (alternative to password) |
| `--no-cert`   | Skip embedding TLS certificate (Slipstream). The client then cannot check that it talks to your server |
| `--readable`  | Print the human-readable form                     |

For an SSH backend, share first logs in to the SSH server with the credentials given, so a URL with wrong ones is never made. Given both `--password` and `--key`, it checks them together, as for a server that wants both (`AuthenticationMethods publickey,password`), and each on its own otherwise.

The generated URL encodes transport config (domain, cert/pubkey), backend config (type, credentials), and can be imported with `dnstc tunnel import`, except for VayDNS tunnels and custom backends, which dnstc does not support yet. URLs from dnstm v0.7.x and earlier use an older format (with a `v` field, and the SSH key as `key`).

### Passwords

Other users of the server can see a password given with `--password` in the process list, the shell saves it in its history, and `sudo` writes it to the system's log. `--password-stdin` reads it from standard input instead, as one line:

```bash
dnstm backend auth -t socks -u me --password-stdin < password.txt
```

On a terminal, it asks for the password without showing it. It works with `backend add`, `backend auth` and `tunnel share`. `--key` takes a file name, so a key never appears there. `reverse join -` reads its link in the same way.

## Reverse Tunnel Commands

A reverse tunnel gives a restricted server a way out to the internet through another server. Its programs upload fast and download slowly. See [Reverse Tunnels](REVERSE.md) for the whole picture, and for when a direct tunnel is better.

```bash
dnstm reverse add -d <domain> [flags]      # On the restricted server
dnstm reverse join (<link> | -) [flags]    # On the server that becomes the way out
dnstm reverse list                         # List the reverse tunnels of this server
dnstm reverse status -t <tag>              # Show whether it works, or what is wrong
dnstm reverse logs -t <tag> [-n lines]     # Show logs
dnstm reverse start -t <tag>               # Start it, or restart it
dnstm reverse stop -t <tag>                # Stop it
dnstm reverse remove -t <tag> --force      # Remove it, or a service that `list` shows as "not in the config"
dnstm reverse share -t <tag>               # Print the link again (only where it was added)
```

`list`, `status`, `logs`, `start`, `stop` and `remove` work on both servers.

`reverse add` creates a VayDNS tunnel and a backend of its own, both with the tag given. The tunnel is a normal one: the tunnel and router commands work on it too, and take the proxy's service along. In single mode, it runs only as the active tunnel. The proxy gets a generated login, which `reverse status` shows. `tunnel remove` removes the backend as well, and `tunnel share` prints the same link as `reverse share`.

| Flag of `reverse add` | Description                                                                                  |
| --------------------- | -------------------------------------------------------------------------------------------- |
| `--domain`, `-d`      | Domain name (required)                                                                       |
| `--tag`, `-t`         | Tag (auto-generated if omitted; see [Tags](CONFIGURATION.md#tags))                           |
| `--proxy-port`        | Port of the SOCKS5 proxy on 127.0.0.1 (default: 1080, or the next free one)                  |
| `--record-type`       | DNS record type (txt, cname, a, aaaa, mx, ns, srv)                                           |
| `--mtu`               | MTU (512-1400, default: 1232; at least 730 with `--record-type a`)                           |

| Flag of `reverse join` | Description                                                                                 |
| ---------------------- | ------------------------------------------------------------------------------------------- |
| `--tag`, `-t`          | Tag on this server (default: the one in the link, with a number if it is taken)             |
| `--resolver`           | DNS resolver to use: an address (UDP), or `tcp://`, `tls://` or `https://`. Give up to 5, with commas or several flags, to have them used together (default: `8.8.8.8,1.1.1.1`) |

`reverse join` takes the link in both forms, also with text around it. With `-` in place of the link, it asks for the link, or reads it from standard input: that keeps this secret out of the system's log, where `sudo` writes the arguments of a command. It installs `vaydns-client` unless a copy of at least the version that dnstm pins is there, which the `dnstm` user can run. `reverse join` and, on the way out, `reverse start` wait up to 20 seconds for the tunnel. If it does not work by then, they say what is wrong and exit non-zero, while the service goes on trying.

## Backend Commands

Manage backend services that tunnels forward traffic to.

```bash
dnstm backend list                         # List all backends
dnstm backend available                    # Show available backend types
dnstm backend add [flags]                  # Add new backend
dnstm backend remove -t <tag> --force      # Remove backend (not built-in, not in use)
dnstm backend status -t <tag>              # Show backend status
dnstm backend auth -t socks -u <user> -p <password>  # Set SOCKS5 credentials
dnstm backend auth -t socks --disable      # Turn SOCKS5 authentication off: everyone who can use a tunnel to it gets in
```

### Backend Add Flags

```bash
# Add a Shadowsocks backend
dnstm backend add \
  --type shadowsocks \
  -t ss-primary \
  --password "my-password" \
  --method aes-256-gcm

# Add a custom target backend
dnstm backend add \
  --type custom \
  -t web-server \
  --address 127.0.0.1:8080
```

| Flag               | Description                                                   |
| ------------------ | ------------------------------------------------------------- |
| `--type`           | Backend type: `shadowsocks` or `custom`                       |
| `--tag`, `-t`      | Unique identifier for the backend (auto-generated if omitted) |
| `--address`, `-a`  | Target address (for custom backends)                          |
| `--password`, `-p` | Shadowsocks password (auto-generated if empty)                |
| `--password-stdin` | Read the Shadowsocks password from standard input             |
| `--method`, `-m`   | Shadowsocks encryption method                                 |

### Backend Types

| Type          | Description                                              | Addable       |
| ------------- | -------------------------------------------------------- | ------------- |
| `socks`       | Built-in SOCKS5 proxy (`dnstm-socks`, on 127.0.0.1)       | No (built-in) |
| `ssh`         | Built-in SSH server (127.0.0.1:22)                       | No (built-in) |
| `shadowsocks` | Shadowsocks server (slipstream only, uses SIP003 plugin) | Yes           |
| `custom`      | Custom target address                                    | Yes           |

**Notes:**

- A backend of type `reverse` belongs to a reverse tunnel: `reverse add` and `reverse remove` manage both.
- SOCKS and SSH backends are created automatically during installation and cannot be added manually. The built-in ones are `socks` and `ssh`; a `socks` or `ssh` backend under another tag (from `config load`) points at a server of your own and can be removed.
- DNSTT and VayDNS transports do not support the `shadowsocks` backend type.
- Clients of a new `shadowsocks` backend cannot reach the server itself or its private networks; see `block_private` in [CONFIGURATION.md](CONFIGURATION.md#shadowsocks-backend).

## Config Commands

Manage configuration files.

```bash
dnstm config export [-o file]              # Export current config to stdout or file
dnstm config load <file>                   # Load and deploy config from file
dnstm config validate <file>               # Validate config file without deploying
```

### Config Export

```bash
# Export to stdout
dnstm config export

# Export to file
dnstm config export -o backup.json
```

The export contains the backends' passwords and the secrets and logins of reverse tunnels in plain text, so keep it private. It does not contain the tunnels' keys and certificates, only their paths: for a full backup, also copy `/etc/dnstm/tunnels`.

### Config Load

```bash
# Load from file (validates and saves to /etc/dnstm/config.json)
dnstm config load my-config.json
```

Loading a config restarts every tunnel, also those that did not change, so their clients are disconnected for a moment.

### Config Validate

```bash
# Validate without deploying
dnstm config validate my-config.json
```

## Mode Command

Show or switch operating mode (subcommand of `router`).

```bash
dnstm router mode              # Show current mode
dnstm router mode single       # Switch to single-tunnel mode
dnstm router mode multi        # Switch to multi-tunnel mode
```

**Single-tunnel mode:**

- One tunnel active at a time
- Transport binds directly to external IP:53
- Lower overhead (no DNS router process)

**Multi-tunnel mode:**

- All tunnels run simultaneously
- DNS router handles domain-based routing
- Each domain routes to its designated tunnel

Switching to multi mode starts every tunnel, including those you had stopped with `tunnel stop`: in single mode every tunnel but the active one is stopped, so dnstm cannot tell which ones you stopped yourself. Stop them again after the switch.

A mode switch is all or nothing: if any step fails, or a service does not stay running for a few seconds, the previous config and services are restored. If another program holds port 53, the switch fails and names it; dnstm never kills it. Ctrl-C, SIGTERM or a dropped SSH session while dnstm changes services (a switch, start, stop, restart or uninstall, or adding or removing a tunnel) take effect only once it has finished and reported its result; in the interactive menu, dnstm then exits without waiting for a key, leaving the result on the terminal.

## Switch Command

Switch active tunnel in single-tunnel mode (subcommand of `router`).

```bash
dnstm router switch -t <tag>   # Switch to named tunnel
```

In the menu (`sudo dnstm`, then Router), Switch Active shows a tunnel picker.

Like a mode switch, a tunnel switch is restored to the previous state if it fails or the new tunnel does not stay running. Switching to the active tunnel restarts it if it is not running.

`router start` starts every service it can, even if one tunnel fails, and then reports the services that are not running. It also starts the built-in SOCKS proxy (`dnstm-socks`), and enables it at boot, if it does not run and a tunnel that should run needs it: one with the `socks` backend, or with a Shadowsocks backend that has `block_private`. For tunnels with the `socks` backend, another program on the proxy's port, such as a proxy of your own, may take its place: then `dnstm-socks` is not started. `router switch`, `router mode`, `tunnel add`, `tunnel start` and `tunnel restart` start the proxy in the same way.

## SSH Users

Create and manage the users for tunnels with the SSH backend. They can only open tunnels, and have no shell. But they can connect to everything that the server can reach, also to services on its `127.0.0.1` and in its private network. Available from the interactive menu (hidden from CLI help).

```bash
sudo dnstm                 # Main menu → SSH Users
sudo dnstm ssh-users       # Direct access (hidden from --help)
```

This opens [sshtun-user](https://github.com/net2share/sshtun-user#readme), which dnstm installs. The first time, choose "Configure sshd hardening". It is for all SSH logins of the server, also yours, so keep your session open until a new login works. For scripts, run `sudo sshtun-user configure` once, and then `sudo sshtun-user create NAME --pubkey KEY`. It needs OpenSSH 8.2 or newer.

## Update Command

Check for and install updates to dnstm and transport binaries.

```bash
dnstm update                           # List available updates
dnstm update --check                   # Same: check only, don't install
dnstm update --force                   # Install the available updates
dnstm update --self                    # Only dnstm itself (add --force to install)
dnstm update --binaries                # Only transport binaries (add --force to install)
```

| Flag            | Description                                        |
| --------------- | -------------------------------------------------- |
| `--check`       | Dry-run: show available updates without installing |
| `--force`, `-f` | Install the updates (without it, only list them)   |
| `--self`        | Only update dnstm itself                           |
| `--binaries`    | Only update transport binaries                     |

`--self` and `--binaries` cannot be used together. If the check for a new dnstm release fails, update says so, whatever else it finds. If it fails and nothing else was found, update exits non-zero, so a script can tell "could not check" from "up to date".

To upgrade from v0.7.1, see [Upgrading](UPGRADING.md).

The update process:

- Checks GitHub for a newer dnstm release of the same major version, verifies it against the release's SHA-256 checksum and replaces `/usr/local/bin/dnstm`; a running DNS router, SOCKS proxy and services of reverse tunnels are restarted on the new binary
- Never installs a new major version (such as 1.0.0 from 0.x), also with `--force`; it only says that one is out
- Compares installed transport binaries (with `vaydns-client`, if `reverse join` installed it or a reverse tunnel needs it) with the versions dnstm pins and installs newer ones the same way, each verified against its release's checksums (Shadowsocks: against hashes built into dnstm). After updating itself, dnstm has the new version do this, so the new release's pins apply; a binary missing from disk is installed too
- Services keep running while files download; each new file replaces the old one in a single step, and only running services that use an updated binary are restarted
- A failed download or checksum leaves the installed binary and its services untouched
- After installing a new sshtun-user, update (and install) runs `sshtun-user configure --refresh`. On a server where sshtun-user configured sshd, this applies its new sshd rules, reloads sshd and repairs users left in both tunnel groups. It also takes care of:
  - **fail2ban:** it replaces the jail if it is from a version up to v0.3.7, which never worked, or does not cover the ports sshd uses. An edited jail is left alone, and fail2ban stays off where it is turned off. IPs are banned after 5 failed SSH logins in 10 minutes: for an hour, longer for repeat offenders
  - **Login penalties** (`/etc/ssh/sshd_config.d/99-tunnel-penalties.conf`, OpenSSH 9.8 and newer): it exempts logins from the server itself, where all tunnel users come from. Otherwise a few wrong passwords of one user lock out the others. It is not added if you turned the penalties off or have an exemption list of your own. sshd then no longer slows down password guessing through a tunnel, so use strong passwords
  - **Visited sites** (`/etc/ssh/sshd_config.d/99-tunnel-log.conf`): it keeps them out of the log, where sshd named one each time a tunnel user's connection to it failed. That hides sshd's other messages about these users too, such as `Accepted password` and wrong passwords; PAM still logs their logins and wrong passwords. A second jail, `sshtunnel-pam`, counts PAM's messages about wrong passwords. PAM logs one per connection, which can try up to 3 passwords. Other jails and tools that read only sshd's messages no longer see them. The log stays as it is, and the update says so, if fail2ban runs without sshtun-user's jail, if you changed that jail or turned it off, or if sshd does not use PAM
  - **To undo** either of these two sshd settings, empty its file and reload sshd. A deleted file is created again
  - **Key exchange** (`KexAlgorithms` in `/etc/ssh/sshd_config.d/99-tunnel-base.conf`): from OpenSSH 8.9 on, it lets sshd offer post-quantum key exchanges, without which newer SSH clients show a warning at login. It replaces only the line that sshtun-user wrote. Nothing changes where another setting decides, such as the crypto policy of RHEL and its relatives. To go back to curve25519 alone, set `KexAlgorithms curve25519-sha256@libssh.org,curve25519-sha256` there and reload sshd
  - **If the refresh fails**, update keeps the new binary, reports the error and exits non-zero. The next update does not try again: fix the cause and run `sshtun-user configure --refresh` yourself. If sshd refused to reload, first delete each file that the error names

## Uninstall

Remove all dnstm components, from the menu or the CLI.

```bash
dnstm uninstall --force
```

This removes:

- All tunnel services: every `dnstm-*.service` unit in `/etc/systemd/system`, found by name, so a missing or broken config does not stop it. Drop-in overrides (`dnstm-*.service.d/`) are kept.
- DNS router and SOCKS proxy services
- Configuration files (`/etc/dnstm/`) and the `dnstm` user
- The binaries dnstm installed, as recorded in `/etc/dnstm/versions.json`
- The port-53 firewall rules marked as dnstm's

A binary or port-53 rule that dnstm has no record of adding is kept, since it may be yours. Uninstall prints the commands that remove these. Older versions did not mark their firewall rules, so those are kept too.

SSH tunnel users, and the sshd and fail2ban settings sshtun-user made for them, also stay. To remove them, use `dnstm ssh-users` before you uninstall.

Every step runs even if one fails; the failures are listed at the end and the command exits non-zero. Run `dnstm uninstall --force` again once the cause is fixed (from the menu too: while the configuration is gone it offers only Install; otherwise Install comes first).

**Note:** The dnstm binary is kept for easy reinstallation. To fully remove: `rm /usr/local/bin/dnstm`

## Examples

### Quick Setup

```bash
# Install and initialize
sudo dnstm install --mode single

# Add Shadowsocks backend
sudo dnstm backend add \
  --type shadowsocks \
  -t ss-primary \
  --password "my-password"

# Add Slipstream tunnel
sudo dnstm tunnel add -t main \
  --transport slipstream \
  --backend ss-primary \
  --domain t.example.com

# Check status
sudo dnstm router status
```

### Multiple Tunnels

```bash
# Install in multi mode
sudo dnstm install --mode multi

# Add the Shadowsocks backend the first tunnel uses
sudo dnstm backend add --type shadowsocks -t ss-primary

# Add tunnels with different transports
sudo dnstm tunnel add -t slipstream-1 \
  --transport slipstream \
  --backend ss-primary \
  --domain t1.example.com

sudo dnstm tunnel add -t dnstt-1 \
  --transport dnstt \
  --backend socks \
  --domain t2.example.com

sudo dnstm tunnel add -t vaydns-1 \
  --transport vaydns \
  --backend socks \
  --domain t3.example.com

# VayDNS with custom parameters
sudo dnstm tunnel add -t vaydns-custom \
  --transport vaydns \
  --backend socks \
  --domain t4.example.com \
  --idle-timeout 30s \
  --keepalive 5s \
  --record-type cname
```

### Switch Between Tunnels

```bash
# Switch to single mode
sudo dnstm router mode single

# Switch active tunnel
sudo dnstm router switch -t slipstream-1
```

### Export and Restore Configuration

```bash
# Export current config
sudo dnstm config export -o backup.json

# Validate before deploying
dnstm config validate backup.json

# Restore on this server (existing keys are reused)
sudo dnstm config load backup.json

# Load on another server (keys are generated there; re-share client configs)
sudo dnstm config load backup.json
```
