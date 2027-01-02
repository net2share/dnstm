# Commands and menu

You can use DNSTM with a menu or with commands. Both need root, so begin with `sudo`. The help, `dnstm --version` and `dnstm config validate` also work without it.

```sh
sudo dnstm                      # Open the menu
sudo dnstm tunnel list          # Run a command
dnstm tunnel add --help         # Show all flags of a command
dnstm tunnel                    # Show the commands for tunnels
```

Commands do not ask whether you are sure. So the `remove` commands and `uninstall` need `--force`, and change nothing without it. **`config load` also removes things, and needs no `--force`,** see [Config commands](#config-commands). Only `ssh-users` opens a menu of its own.

On this page, words in capital letters stand for your own values: `-t TUNNEL` is the name of a tunnel. DNSTM calls this name a **tag**. The [rules for tags](CONFIGURATION.md#tags) are in the configuration page.

## Interactive menu

```sh
sudo dnstm
```

| Entry | What is there |
| --- | --- |
| Install | Only if something is missing: set up DNSTM, or finish or repair the installation |
| Tunnels | Add a tunnel. Choose one for Status, Share, Domains (only VayDNS), Logs, Start, Restart, Stop and Remove. In single mode, tunnels that are not active have "Make active" |
| Reverse tunnels | Set up this server as the restricted one or as the way out. Choose one for its status, link, domains, logs and more |
| Backends | Add a backend. Choose one for Status and Remove, and for the login of a SOCKS backend |
| Router | Mode, active tunnel (single mode), Status, Start/Restart, Stop, Logs |
| Update | Look for updates, and install them |
| Uninstall | Remove DNSTM |
| SSH Tunnel Users | Users for tunnels with the SSH backend |

These are not in the menu, only commands: `config export`, `config load`, `config validate`, `backend available`, `install --force`, and some flags of `tunnel add`, such as `--port`.

## Install command

The [install script](../README.md#quick-start) already runs this command. Run it yourself only to finish or repair an installation, or if you built DNSTM from source.

```sh
sudo dnstm install                         # Set up, or finish an installation that was interrupted
sudo dnstm install --force                 # Do all steps again, and keep the programs that are there
sudo dnstm install --force --redownload    # Also download all programs again
```

| Flag | Description |
| --- | --- |
| `--force`, `-f` | Install again on a server that is set up. Tunnels, keys and the mode stay |
| `--redownload` | With `--force`: download the tunnel programs and sshtun-user again, also if a file is broken or is your own build. Running tunnels restart, which disconnects their clients for a moment |
| `--mode`, `-m` | `single` (default) or `multi`. With `--force`, it switches the mode, as [`router mode`](#single-mode-and-multi-mode) does |

It does this:

- It creates the system user `dnstm`, the configuration in `/etc/dnstm`, and the systemd services.
- It downloads the tunnel programs to `/usr/local/bin`.
- It starts the built-in SOCKS5 proxy, with a generated user and password.
- It opens port 53 in the firewall, for UDP and TCP, and warns if another program uses this port.

If one of the tunnel programs is missing later, DNSTM refuses all commands that start tunnels. `sudo dnstm install` puts it back.

## Tunnel commands

**Before you remove a tunnel:** its key or certificate is deleted too. A new tunnel gets a new one, also with the same name and domain, and clients need its link.

```sh
sudo dnstm tunnel list                        # All tunnels, and whether they run
sudo dnstm tunnel add FLAGS                   # Add a tunnel
sudo dnstm tunnel status -t TUNNEL            # Settings, and the public key or the fingerprint of the certificate
sudo dnstm tunnel share -t TUNNEL             # The link for clients
sudo dnstm tunnel logs -t TUNNEL              # The last 50 lines of the log
sudo dnstm tunnel logs -t TUNNEL -n 200       # More lines
sudo dnstm tunnel start -t TUNNEL             # Start it, or restart it if it runs
sudo dnstm tunnel restart -t TUNNEL           # Restart it, only if it runs
sudo dnstm tunnel stop -t TUNNEL              # Stop it. It stays off after a reboot
sudo dnstm tunnel remove -t TUNNEL --force    # Remove it, and delete its key

# Only VayDNS: give it another domain, or take one away
sudo dnstm tunnel domain add -t TUNNEL -d DOMAIN
sudo dnstm tunnel domain remove -t TUNNEL -d DOMAIN --force
```

The status of a tunnel is one of these:

| Status | Meaning |
| --- | --- |
| Running | It runs |
| Stopped | It does not run |
| Failing | It crashes again and again, or systemd gave up on it. Look at its log |
| Not installed | Its systemd service is missing. Start the tunnel, and DNSTM creates it again |

After `add`, `start` and `restart`, DNSTM checks for a few seconds that the tunnel keeps running. If it does not, you get an error that says which log to read, or which other program uses port 53. systemd goes on trying to start the tunnel until you fix or stop it.

In single mode, only the active tunnel can run, so `tunnel start` refuses the others. See [Single mode and multi mode](#single-mode-and-multi-mode).

### Tunnel add flags

[Set the DNS records](../README.md#quick-start) of the domain first. Then add the tunnel, for example one with VayDNS and the built-in SOCKS5 proxy, which we recommend for new tunnels:

```sh
sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend socks --domain t.example.com
```

In single mode, the first tunnel starts at once. A second one is only added: make it the active one with `router switch`, or run all tunnels at once with `router mode multi`. In the menu, DNSTM asks whether to switch to multi mode.

These flags are for all tunnels:

| Flag | Description |
| --- | --- |
| `--transport` | Required: `vaydns`, `dnstt` or `slipstream` |
| `--backend`, `-b` | Required: the tag of the [backend](#backend-commands), such as `socks` or `ssh` |
| `--domain`, `-d` | Required: the domain of the tunnel. Its NS record points to this server. In multi mode, each tunnel should have [a registered domain of its own](#a-registered-domain-for-each-tunnel). A VayDNS tunnel can get [more domains](#domains-of-a-tunnel) afterwards |
| `--tag`, `-t` | Name of the tunnel. Without it, DNSTM makes one up |
| `--port`, `-p` | Local port in multi mode, from 1024 to 65535. Without it, DNSTM chooses a free one |

**Keep the domain short,** because it takes room from the data. With VayDNS and up to 51 characters, clients can connect with their default settings. With more, they may need a higher `-max-qname-len`, and many resolvers drop such long names. `dnstt-client` takes at most 101 characters, and `slipstream-client` only 33. Some networks let [only short names](#short-names) through.

The rest is optional, and the defaults are right for most servers. `--mtu` is for VayDNS and DNSTT, all others are only for VayDNS:

| Flag | Default | Description |
| --- | --- | --- |
| `--mtu` | 1232 | Largest DNS answer in bytes, from 512 to 1400. With `--record-type a` at least 730 |
| `--record-type` | `txt` | DNS record type in the links for clients: `txt`, `cname`, `a`, `aaaa`, `mx`, `ns` or `srv`. With `a`, the server answers only this type, otherwise all |
| `--idle-timeout` | `10s` (`2m` with `--dnstt-compat`) | A session without any packet ends after some time, which depends on this value. Clients need the same value, and links contain it |
| `--keepalive` | `2s` (`10s` with `--dnstt-compat`) | How often an idle session sends a packet. It must be less than `--idle-timeout`. Clients need the same value, and links contain it |
| `--fallback` | none | UDP address, such as `127.0.0.1:8888`, that gets packets that are not DNS. Only in single mode: in multi mode, the DNS router drops them |
| `--log-level` | `info` | `debug`, `info`, `warning` or `error` |
| `--clientid-size` | none | [Deprecated](CONFIGURATION.md#deprecated-vaydns-settings). Leave it out: clients then find the right size by themselves. Only if hundreds of people use the tunnel, some with a `vaydns-client` before v0.3.0, `4` can help, see [Servers with many users](https://net2share.com/vaydns/upgrading/#servers-with-many-users) of VayDNS |
| `--dnstt-compat` | off | [Deprecated](CONFIGURATION.md#deprecated-vaydns-settings). For clients with `dnstt-client`, use `--transport dnstt` |
| `--queue-size` | 512 | [Deprecated](CONFIGURATION.md#deprecated-vaydns-settings), leave it out. Size of the packet queue, at least 32. Below 256, fast downloads get much slower |
| `--kcp-window-size` | half the queue | [Deprecated](CONFIGURATION.md#deprecated-vaydns-settings), leave it out. [KCP window](CONFIGURATION.md#kcp-window) in packets, at most the size of the queue and at most 65535. Below 128, fast downloads get much slower |
| `--queue-overflow` | `drop` | [Deprecated](CONFIGURATION.md#deprecated-vaydns-settings), leave it out. What happens when the queue is full: `drop` packets, or `block` the senders |

For example, a tunnel with an idle timeout of its own, and with CNAME records:

```sh
sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend socks --domain t.example.com \
  --idle-timeout 30s --keepalive 5s --record-type cname
```

To change a tunnel later, edit the [configuration](CONFIGURATION.md) with `config export` and `config load`. Only the domains have commands of their own:

### Domains of a tunnel

A VayDNS tunnel can have up to 8 domains, which clients use at the same time. [Several domains](CONFIGURATION.md#several-domains) says when that helps, and [Another domain](CONFIGURATION.md#another-domain) how to move a tunnel to a new one.

```sh
sudo dnstm tunnel domain add -t my-tunnel -d t.example.net               # Add a domain
sudo dnstm tunnel domain add -t my-tunnel -d t.example.net --first       # Add it as the first one, or make it the first
sudo dnstm tunnel domain remove -t my-tunnel -d t.example.net --force    # Remove it
```

`-t` and `-d` are required. In the menu, choose Tunnels, the tunnel, and Domains. To remove a domain there, or to make it the first, choose it.

- **`add`** prints the DNS records of the new domain. Set them first, and check them with `dig +trace NS t.example.net`. Then [share](#share-a-tunnel) the tunnel again. Old links go on working with the domains that they have. `add` warns you, but still adds the domain, if it is much longer than the others, or if this tunnel or another one already has a name below the same registered domain.
- **`--first`** is for older clients and apps, which use only the first domain of a link. The one that was the first stays as a further domain. If the tunnel has the new one already, it only moves to the front, and nothing restarts. Share the tunnel again afterwards.
- **`remove`** needs `--force`. Without it, it only says who loses the connection: links that have only this domain stop working, and with older clients and apps also links that begin with it. If it is the first one now, the next one takes its place. The last domain cannot be removed.
- **If the tunnel runs, it restarts** when you add or remove a domain, which disconnects its clients for a moment. In multi mode, the DNS router restarts too. If one of them does not keep running, DNSTM goes back to the domains that the tunnel had.
- **Lists** show only the first domain and the number of the others, such as `t.example.com +1`. `tunnel status` shows all.
- **For a reverse tunnel,** use these commands on the restricted server, see [Several domains](REVERSE.md#several-domains) there.

## Share a tunnel

`tunnel share` prints a `dnst://` link with everything that a client needs: the domain or domains, the public key or certificate, and the login of the backend. [Client setup](CLIENT.md) says what to do with it.

**Keep the link private.** Everybody who has it can use the tunnel, and it contains the password or key.

```sh
sudo dnstm tunnel share -t my-tunnel --readable    # Readable form, to copy the values into a client
sudo dnstm tunnel share -t my-tunnel               # Encoded form, in which the domain is not plain to see
```

Both forms contain the same, and everybody can decode the second one. The menu shows both. The [dnst:// URL specification](https://github.com/net2share/dnst-url-spec) describes them.

**With the SSH backend,** the link also needs the login of a user on this server. Take a [tunnel user](#ssh-tunnel-users), never your own account. This command asks for the password:

```sh
sudo dnstm tunnel share -t my-tunnel --user USER --password-stdin
```

DNSTM first tries to log in with it, so you never get a link with a wrong password.

| Flag | Description |
| --- | --- |
| `--tag`, `-t` | Required: the tunnel |
| `--readable` | Print the readable form |
| `--user` | SSH backend, required, together with a password or a key: a user that exists on this server |
| `--password-stdin` | SSH backend: ask for the password, or [read it from standard input](#passwords) |
| `--password` | SSH backend: the password. Other users of the server can see it, so prefer `--password-stdin` |
| `--key` | SSH backend: file with a private key without a passphrase, which goes into the link. Instead of the password, or together with it if the SSH server wants both |
| `--no-cert` | Slipstream: leave the certificate out. The client then cannot check that it talks to your server |

## Router commands

These commands are for all tunnels together.

```sh
sudo dnstm router status               # Mode, and what runs
sudo dnstm router start                # Start everything, or restart it if it runs
sudo dnstm router restart              # The same as start
sudo dnstm router stop                 # Stop the tunnels and the DNS router
sudo dnstm router logs                 # Log of the DNS router, or of the active tunnel in single mode
sudo dnstm router logs -n 200          # More lines than 50
sudo dnstm router mode                 # Show the mode
sudo dnstm router mode multi           # Run all tunnels at once
sudo dnstm router mode single          # Run only one
sudo dnstm router switch -t TUNNEL     # Single mode: choose the active tunnel
```

**If you are connected to the server through one of its tunnels,** you lose this connection for a moment if a command restarts that tunnel, and for good if it stops it, as `router stop` does. These commands finish their work also without your connection.

- **`router start`** starts the active tunnel in single mode. In multi mode, it starts the DNS router and all tunnels except those that you stopped with `tunnel stop`. If one fails, the others still start, and you get an error with the names of those that do not run.
- **`router stop`** stops them. They stay off, also after a reboot, until you start them again, or load a configuration. On a server that is the way out of a reverse tunnel, that one goes on: stop it with `reverse stop`.
- **After a reboot,** everything that ran starts again by itself. A service that crashes starts again after 5 seconds.
- **If the systemd service of a tunnel is missing,** `router start` and `tunnel start` create it again.
- **The SOCKS proxy** starts with them if a tunnel needs it, also with `tunnel start`, `tunnel restart` and `tunnel add`. If you run a proxy of your own on its port, tunnels with the `socks` backend use that one.

### Single mode and multi mode

| | Single mode (default) | Multi mode |
| --- | --- | --- |
| What runs | One tunnel, the active one | All tunnels at once |
| Port 53 | The tunnel listens there itself | A DNS router listens there, and passes each query on to the tunnel with that domain |
| Domains | Tunnels can have the same one | No two tunnels can have the same one. Otherwise, DNSTM refuses the switch |

Two tunnels at once, for example one for the proxy and one for SSH:

```sh
sudo dnstm router mode multi
sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend socks --domain t.example.com
sudo dnstm tunnel add -t my-ssh --transport vaydns --backend ssh --domain s.example.net
```

Here, each tunnel has [a registered domain of its own](#a-registered-domain-for-each-tunnel). This matters when both are busy.

- **The switch to multi mode starts every tunnel,** also those that you had stopped. Stop them again after it.
- **The switch to single mode** stops all tunnels but one: the one that was active before, or else the first one that is not stopped.
- **If you remove the active tunnel** in single mode, no other one takes its place. Choose one with `router switch`.
- **If a switch fails,** or a tunnel does not keep running after it, DNSTM goes back to what ran before. If another program uses port 53, the error names it. DNSTM never stops such a program.

### A registered domain for each tunnel

**In multi mode, two tunnels should not have names below the same registered domain,** such as `t.example.com` and `u.example.com`. Take `t.example.com` and `t.example.net` instead. The registered domain is the part that somebody has registered, such as `example.com` or `example.co.uk`.

Large DNS resolvers count all queries below a registered domain together. If two tunnels share one and both are busy, a resolver can stop answering for both, in our tests for about 15 minutes. This affects everybody who uses one of them.

- Another name below the same domain does not help, also not as a [further domain](#domains-of-a-tunnel) of the same tunnel. `config validate` and `config load` also warn about tunnels with two such domains.
- The same holds for tunnels on different servers, but DNSTM looks only at the tunnels of its own server, not at reverse tunnels for which it is the way out.
- DNSTM advises against such a domain when you add a tunnel or a further domain, and when you switch to multi mode. You can go on anyway.
- In multi mode, `tunnel list`, `tunnel status`, `config validate` and `config load` name the tunnels that share a registered domain, except those that you stopped with `tunnel stop`. To move one, see [Another domain](CONFIGURATION.md#another-domain).

## Backend commands

A backend is what a tunnel leads to.

```sh
sudo dnstm backend list                         # All backends
sudo dnstm backend available                    # The types, and whether this server has what they need
sudo dnstm backend status -t BACKEND            # Settings with the password, and the tunnels that use it
sudo dnstm backend add FLAGS                    # Add a backend
sudo dnstm backend remove -t BACKEND --force    # Remove one that no tunnel uses
sudo dnstm backend auth -t socks FLAGS          # Change the login of the SOCKS proxy, or turn it off
```

### Backend types

| Type | What it is | How to get one |
| --- | --- | --- |
| `socks` | The built-in SOCKS5 proxy, with the tag `socks`. It listens only on `127.0.0.1` | Always there |
| `ssh` | The SSH server of this machine, at `127.0.0.1:22`, with the tag `ssh` | Always there |
| `shadowsocks` | An encrypted proxy. Only for Slipstream tunnels | `backend add` |
| `custom` | Any TCP address, for example a proxy of your own | `backend add` |
| `reverse` | Belongs to a reverse tunnel | `reverse add` adds it, and `reverse remove` removes it |

If your SSH server uses another port than 22, change the address of the `ssh` backend with `config export` and `config load`.

### Backend add flags

```sh
# A program of your own on this server
sudo dnstm backend add --type custom -t my-proxy --address 127.0.0.1:8080

# Shadowsocks, and a Slipstream tunnel that uses it
sudo dnstm backend add --type shadowsocks -t my-ss
sudo dnstm tunnel add -t my-tunnel --transport slipstream --backend my-ss --domain t.example.com
```

| Flag | Description |
| --- | --- |
| `--type` | Required: `custom` or `shadowsocks` |
| `--tag`, `-t` | Name of the backend. Without it, DNSTM makes one up |
| `--address`, `-a` | `custom`, required: host and port |
| `--method`, `-m` | `shadowsocks`: `aes-256-gcm` (default), `aes-128-gcm` or `chacha20-ietf-poly1305` |
| `--password-stdin` | `shadowsocks`: ask for the password, or [read it from standard input](#passwords). Without a password, DNSTM generates one, which is best |
| `--password`, `-p` | `shadowsocks`: the password. Other users of the server can see it, so prefer one of the other ways |

Clients of a new `shadowsocks` backend cannot reach the server itself and its private networks, see [Shadowsocks backend](CONFIGURATION.md#shadowsocks-backend).

### Login of the SOCKS proxy

The installation generates a user and a password. `sudo dnstm backend status -t socks` shows them. To set your own:

```sh
sudo dnstm backend auth -t socks --user USER --password-stdin
```

The proxy restarts, and clients need the new login: [share](#share-a-tunnel) the tunnels again.

To turn the login off, for programs that cannot log in to a proxy, use `--disable`. **Everybody who can use a tunnel to the proxy then gets to the internet through your server without a password.** With Slipstream, knowing the domain is enough.

```sh
sudo dnstm backend auth -t socks --disable
```

| Flag | Description |
| --- | --- |
| `--tag`, `-t` | Required: `socks`, or another backend of the type `socks` from your configuration file. For such a proxy of your own, DNSTM only puts the login into links |
| `--user`, `-u` | The user. Always together with a password |
| `--password-stdin` | Ask for the password, or [read it from standard input](#passwords) |
| `--password`, `-p` | The password. Other users of the server can see it, so prefer `--password-stdin` |
| `--disable` | Turn the login off |

## Reverse tunnel commands

A reverse tunnel gives a server on a restricted network a way out through another server. [Reverse tunnels](REVERSE.md) says when it is the right choice, and how to set it up step by step.

```sh
sudo dnstm reverse add -d r.example.com          # On the restricted server
sudo dnstm reverse join 'dnst://...'             # On the other server, the way out. The link is a secret, see Passwords below
sudo dnstm reverse share -t TUNNEL               # Print the link again, on the restricted server

# On both servers
sudo dnstm reverse list                          # All reverse tunnels of this server
sudo dnstm reverse status -t TUNNEL              # Whether it works, or what is wrong
sudo dnstm reverse logs -t TUNNEL                # The last 50 lines of the log, more with -n
sudo dnstm reverse start -t TUNNEL               # Start it, or restart it if it runs
sudo dnstm reverse stop -t TUNNEL                # Stop it. It stays off after a reboot
sudo dnstm reverse remove -t TUNNEL --force      # Remove it from this server
```

| Flag of `reverse add` | Description |
| --- | --- |
| `--domain`, `-d` | Required: the domain. Its NS record points to this server. In multi mode, each tunnel should have [a registered domain of its own](#a-registered-domain-for-each-tunnel) |
| `--tag`, `-t` | Name of the reverse tunnel. Without it, DNSTM makes one up |
| `--proxy-port` | Port of the SOCKS5 proxy on `127.0.0.1`, for the programs on this server. Default: 1080, or the next free one |
| `--record-type` | DNS record type: `txt` (default), `cname`, `a`, `aaaa`, `mx`, `ns` or `srv` |
| `--mtu` | Largest DNS answer in bytes, from 512 to 1400. Default: 1232. With `--record-type a` at least 730 |

| Flag of `reverse join` | Description |
| --- | --- |
| `--tag`, `-t` | Name on this server. Default: the one in the link, with a number if it is taken |
| `--resolver` | DNS resolvers, at most 5, used together: with commas, or with several flags. Each is an address, or one with `tcp://`, `tls://` or `https://`. Default: `8.8.8.8,1.1.1.1` |

- **On the restricted server,** a reverse tunnel is also a normal tunnel: `tunnel` and `router` commands work with it too. In single mode, it runs only as the active tunnel. If you remove it here, its link no longer works. It can have [several domains](REVERSE.md#several-domains).
- **On the way out,** `reverse join` and `reverse start` wait up to 20 seconds for the tunnel. If it does not work by then, they say why and end with an error, but DNSTM goes on trying. If the domains or settings of the tunnel have changed on the restricted server, run `reverse join` again with the new link. The name stays, and so do the resolvers, unless you give `--resolver`.

## Config commands

These commands save, check and load the [configuration file](CONFIGURATION.md).

```sh
sudo dnstm config export                   # Print the configuration
sudo dnstm config export -o backup.json    # Write it to a file
sudo dnstm config validate backup.json     # Check a file, and change nothing
sudo dnstm config load backup.json         # Replace the whole setup with this file
```

`config validate` needs `sudo` only for a file that you cannot read yourself, such as an export.

**Before you load a file:**

- **It replaces everything.** Tunnels and reverse tunnels that are not in the file are removed, and their clients can no longer connect. Their keys stay in `/etc/dnstm/tunnels`, so if you load a file that has these tunnels, the links work again. To get rid of the keys, delete the folder with the name of the tunnel.
- **All tunnels restart,** also those that did not change, so their clients are disconnected for a moment. Tunnels that you had stopped with `router stop` start again. If you are connected through one of the tunnels, your connection breaks, but the command finishes.
- If something fails, DNSTM goes back to the setup that ran before.

### Back up and restore

An export contains the passwords, but not the keys of the tunnels, so save these too. Keep both private:

```sh
sudo dnstm config export -o backup.json
sudo mkdir -p -m 700 tunnels-backup
sudo cp -r /etc/dnstm/tunnels/. tunnels-backup/
```

To move to another server:

1. Copy `backup.json` and `tunnels-backup` to the new server, as root, because only root can read them.
2. [Install DNSTM](../README.md#2-install-dnstm-on-the-server) on the new server.
3. Put the keys in place. **Without them, DNSTM makes new ones, and all clients need new links.**

   ```sh
   sudo cp -r tunnels-backup/. /etc/dnstm/tunnels/
   ```

   If a tunnel uses key or certificate files of your own in another place, copy them to the same place. If `listen.address` in `backup.json` has an address of the old server, change it.
4. Load the configuration:

   ```sh
   sudo dnstm config load backup.json
   ```

   It says `reusing existing keys` or `reusing existing certificate` for each tunnel, or `using provided key material` if you have files of your own. If not, the keys are not in the right place.
5. Change the A record of your name server, such as `ns.example.com`, to the address of the new server.
6. Delete the copies on the new server, because they contain passwords and keys.

[SSH Tunnel Users](#ssh-tunnel-users) are not in the backup. Create them again.

## SSH Tunnel Users

This is for tunnels with the `ssh` backend. Tunnel users can only open tunnels, and have no shell. But they can connect to everything that the server can reach, also to services on its `127.0.0.1` and in its private network.

```sh
sudo dnstm ssh-users
```

It opens a menu of its own. In the menu of DNSTM, it is the entry SSH Tunnel Users. The program behind it is [sshtun-user](https://net2share.com/sshtun-user/), which DNSTM installs. It needs OpenSSH 8.2 or newer.

1. The first time, choose "Configure sshd hardening". **This changes the settings for all SSH logins of the server, also yours.** For example, agent and X11 forwarding no longer work, SSH programs that know only old encryption cannot log in any more, and a connection has only 3 tries to log in. Keep your session open until a new login works. It can also set up fail2ban, which blocks addresses for an hour or longer after 5 failed logins in 10 minutes.
2. Choose "Create tunnel user". You can also change, list and delete users here, and remove the whole setup.

Use SSH keys or strong passwords. All tunnel users seem to come from the server itself, so somebody who guesses passwords through a tunnel is not blocked.

For scripts, use the commands of sshtun-user:

```sh
sudo sshtun-user configure                                  # Once. It also installs fail2ban
sudo sshtun-user create USER --pubkey "ssh-ed25519 AAAA..."
sudo sshtun-user list
sudo sshtun-user delete USER
```

### Several people on one server

- **The SOCKS proxy has one login for everybody.** To shut out one person, [change it](#login-of-the-socks-proxy), and give everybody else a new link.
- **With the SSH backend, everybody can have a tunnel user of their own,** and a link of their own with `tunnel share --user`. To shut out one person, delete their tunnel user. This also ends their open connections.
- **DNSTM does not count users or traffic, and cannot limit the speed.** With tunnel users, [the log of sshd](https://net2share.com/sshtun-user/#log-of-tunnel-users) shows who logged in, and when.

## Update command

```sh
sudo dnstm update            # List the updates
sudo dnstm update --force    # Install them
```

| Flag | Description |
| --- | --- |
| `--force`, `-f` | Install the updates |
| `--check` | Only list them, also together with `--force` |
| `--self` | Only DNSTM itself |
| `--binaries` | Only the programs that it uses, such as `vaydns-server`. Not together with `--self` |

In the menu, choose Update. If DNSTM has updated itself, the menu closes. Start it again.

- **DNSTM never updates by itself.** The menu looks for updates when you open it, and tells you.
- **What it updates:** DNSTM, and then the programs that it uses, to the versions that the new DNSTM needs. It also puts back programs that are missing.
- **Tunnels keep running during the download.** After it, only what has changed restarts, which disconnects clients for a moment.
- **Each download is checked** against its SHA-256 checksum. If a download fails, the old program stays and goes on running.
- **If a tunnel that ran before does not work with a new program,** the old program stays, or comes back, for all tunnels that use it. You get an error that names the tunnel and what to do. The next `update` offers the new version again. This does not hold for DNSTM itself.
  - Before anything restarts, the new `vaydns-server` checks the settings of the VayDNS tunnels that run. If it does not start with them, the tunnels go on without a break.
  - After the restart, DNSTM looks for 3 to 11 seconds whether all tunnels that ran before run again. If one does not, they all restart once more, with the old program.
  - A tunnel that kept crashing before the update is started again with the new program. If it still does not run, the new program stays, and the error names the tunnel.
- **If DNSTM cannot read `/etc/dnstm/config.json`,** for example because a comma is missing after an edit by hand, it updates only itself. The other programs stay as they are, and no tunnel restarts. You get an error. Correct the file, and then do what the error says.
- **A closed terminal or a lost SSH session does not stop** the update. If the server loses power in the few seconds of the restart, the next command that you run as root puts the old programs back, for example `sudo dnstm router status`.
- **A new major version,** such as 1.0 after 0.9, is never installed by this command. It only says that there is one.
- **SSH Tunnel Users:** if you have configured sshd with [SSH Tunnel Users](#ssh-tunnel-users), an update of sshtun-user also updates [its settings for sshd and fail2ban](https://net2share.com/sshtun-user/#what-gets-configured). If this fails, you get an error. Fix the cause, and then run `sudo sshtun-user configure --refresh`, because the next update does not try again.

[Upgrading](UPGRADING.md) says what else you have to do for some versions.

## Uninstall

**Before you uninstall:**

- All tunnels are removed, and their keys are deleted. If you may need them again, make a [backup](#back-up-and-restore) first.
- SSH tunnel users stay, and so do the settings for sshd and fail2ban. To remove them too, use `sudo dnstm ssh-users` first, and choose Uninstall there.

```sh
sudo dnstm uninstall --force
```

This removes all services of DNSTM, `/etc/dnstm`, the user `dnstm`, the programs that DNSTM has downloaded, and its firewall rules for port 53. Programs and firewall rules that may be yours stay, and DNSTM prints the commands that remove them. Changes that you made to a service with `systemctl edit` stay too, in `/etc/systemd/system/dnstm-*.service.d`.

If a step fails, the others still run, and the error names what is left. Fix the cause and run the command again. Use the command for this, because the menu may then offer only Install.

The program `dnstm` itself stays, so that you can install again. To remove it too:

```sh
sudo rm /usr/local/bin/dnstm
```

## Short names

Some networks let only names of up to about 60 characters through. There, VayDNS can work if both sides fit:

- **The domain of the tunnel** has at most 14 characters and 4 labels, the parts between the dots. `t.example.com` has 13 characters and 3 labels. With [several domains](#domains-of-a-tunnel), all of them have to be that short.
- **Clients** use `vaydns-client` with `-max-qname-len 61`.

Downloads work, but uploads are very slow. If a tunnel does not fit such networks, DNSTM says so after `tunnel add` and in `tunnel status`, and `tunnel domain add` warns you if a new domain is too long for them. The tunnel works everywhere else.

If the tunnel has a client ID size of 4, as all that were added with v0.8.1 and v0.8.2, the domain can have at most 11 characters. `tunnel status` shows the size. If you remove `clientid_size` from the [config](CONFIGURATION.md#deprecated-vaydns-settings) and share the link again, 14 are possible. With `--dnstt-compat`, it does not work at all.

See [Resolvers that take only short names](https://net2share.com/vaydns/resolvers/#resolvers-that-take-only-short-names) of VayDNS for more.

## For scripts

### Exit codes and output

- The exit code is `0` if all went well, and `1` after every error. Error messages go to standard error.
- A command that does not know a word or flag, or misses one that is required, does nothing and ends with an error.
- `update` also ends with `0` if it has only listed updates. It ends with an error if it could not check for a new version of DNSTM, unless it found other updates.
- `status` and `list` also end with `0` if a tunnel is Stopped or Failing. To watch a tunnel, use `systemctl is-active dnstm-my-tunnel`. In multi mode, also watch `dnstm-dnsrouter`, with the `socks` backend `dnstm-socks`, and with a reverse backend `dnstm-reverse@my-tunnel`.
- `--force` and other flags without a value also take `true` or `false`, such as `--force=false`.
- Uppercase and lowercase letters in `-t` do not matter: `-t My-Tunnel` finds `my-tunnel`.

To install DNSTM without a question:

```sh
curl -sSL https://raw.githubusercontent.com/net2share/dnstm/main/install.sh | sudo bash -s -- --force
```

On a server that is already set up, this installs the updates instead.

Your shell can complete the commands: `dnstm completion bash --help` says how. It also knows `zsh` and `fish`.

### One change at a time

Only one command can change the server at a time. A second one ends at once with `another dnstm command is changing this server`. The reason can also be a menu that is open somewhere and waits for an answer. Commands that only show something always work.

While DNSTM changes services, Ctrl-C and a lost connection have no effect until the change is done.

### Passwords

**Do not write passwords into a command.** Other users of the server can see them in the list of processes, your shell saves them in its history, and `sudo` writes them to the log of the system.

`--password-stdin` is there for this, for `tunnel share`, `backend add` and `backend auth`. In a terminal, it asks for the password and does not show it. In a script, it reads one line from standard input:

```sh
sudo dnstm backend auth -t socks --user USER --password-stdin < password.txt
```

The link of a reverse tunnel is a secret too. With `-` in its place, `reverse join` asks for it in the same way, see [Reverse tunnels](REVERSE.md).
