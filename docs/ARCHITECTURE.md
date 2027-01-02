# Architecture

How DNSTM works inside, for developers and for people who want to know. To change settings, see [Configuration](CONFIGURATION.md). Where the code is: [Code layout](DEVELOPMENT.md#code-layout).

## Overview

DNSTM is one program, `dnstm`. Its menu and its commands do not run all the time. A command, or an action in the menu, changes `/etc/dnstm/config.json`, writes systemd units from it, and starts or stops them. Then it ends. Everything that runs all the time is a systemd service.

A **tunnel** is a transport (VayDNS, DNSTT or Slipstream), a backend and a domain, or [several domains](CONFIGURATION.md#several-domains) with VayDNS. The transport is a server program of its own, such as `vaydns-server`. It takes the DNS queries of the clients, and passes their connections on to the backend.

## Services

| Service | What it runs | When |
| --- | --- | --- |
| `dnstm-<tag>` | The server program of a tunnel. With a Shadowsocks backend: `ssserver`, which starts `slipstream-server` as its plugin (SIP003) | Single mode: only the active tunnel. Multi mode: all enabled tunnels |
| `dnstm-dnsrouter` | `dnstm dnsrouter serve`, the [DNS router](#dns-router) | Only in multi mode |
| `dnstm-socks` | `dnstm socks serve`, the [SOCKS proxy](#socks-proxy) | Both modes |
| `dnstm-reverse@<tag>` | `dnstm reverse serve <tag>`, for a [reverse tunnel](#reverse-tunnels) | On the restricted server, together with the tunnel. On the way out always, in both modes |

- **At boot:** a service that runs is also enabled, so it comes back after a reboot. One that is stopped is disabled. The reverse service on the restricted server is different: the unit of its tunnel starts it.
- **After a crash,** systemd starts a service again after 5 seconds (`Restart=always`).
- **Units of your own:** if you replace the unit of a tunnel with a link to another file, stopping and starting the tunnel keeps the link. `config load`, a change of the mode and `router switch` write DNSTM's own unit in its place. Your file stays as it is. Changes made with `systemctl edit` stay too.

All services run as the user `dnstm`, and systemd limits what they can do:

- They cannot write to the system, and do not see `/home`, `/root` and the `/tmp` of others (`ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`).
- They cannot get more rights (`NoNewPrivileges`, `RestrictSUIDSGID`), change the kernel's settings, modules or cgroups (`ProtectKernelTunables`, `ProtectKernelModules`, `ProtectControlGroups`), or use realtime scheduling, memory that is both writable and executable, and other execution domains (`RestrictRealtime`, `MemoryDenyWriteExecute`, `LockPersonality`).
- The DNS router, and the active tunnel in single mode, have one extra right: to listen on port 53 (`CAP_NET_BIND_SERVICE`).
- The SOCKS proxy and the services of reverse tunnels do not see `/etc/dnstm/tunnels`, where the keys are.
- A tunnel sees only its own files in `/etc/dnstm`: its folder in `tunnels`, and a key that its configuration has elsewhere there. The rest is hidden (`TemporaryFileSystem=`, `BindReadOnlyPaths=`). Some servers, such as some containers, do not allow systemd to do that. DNSTM tries it before it writes the unit of a tunnel, and leaves these settings out there. `systemctl cat dnstm-TAG` shows whether a tunnel has them.
- Their processes are closed to each other. For that, DNSTM and the tunnel programs that it downloads have the mode `0711`: everybody can run them, but only root can read them. Where such programs do not run, such as in a container for another CPU, which needs an emulator, they keep the mode `0755`. DNSTM does not change programs of your own, such as one named by a `DNSTM_*_PATH` variable.

## Operating modes

### Single mode

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/single-mode-dark.svg">
  <img src="images/single-mode-light.svg" alt="Single mode: DNS resolvers send the queries to port 53 of your server, where the active tunnel listens. It hands the traffic to its backend, which connects to the internet.">
</picture>

Single mode is the default. The active tunnel listens on port 53 of the server's [external address](CONFIGURATION.md#the-address-of-the-server) itself, so there is no other program on the way. All other tunnels are stopped. A second tunnel that you add on the command line is not started; the menu asks whether to switch to multi mode.

Whether DNS over TCP is answered depends on the tunnel: VayDNS does, DNSTT and Slipstream do not.

### Multi mode

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/multi-mode-dark.svg">
  <img src="images/multi-mode-light.svg" alt="Multi mode: DNS resolvers send the queries to port 53 of your server, where the DNS router listens. It passes each query on to the tunnel of that domain. The tunnels listen on 127.0.0.1, from port 5310 on, and hand the traffic to their backends, which connect to the internet.">
</picture>

All enabled tunnels run at once. Each listens on `127.0.0.1`, on a port of its own. The DNS router has port 53, and passes each query on to the tunnel of that domain.

The address of a tunnel is part of its unit. So a change of the mode writes all units that run afterwards, and `router switch` writes those of the old and the new active tunnel.

## DNS router

Adding or starting a tunnel in multi mode starts the router if it is down. `dnstm install --mode multi` alone does not start it. The router reads the tunnels from the configuration when it starts, so a command that adds, starts, stops or removes one, or changes its domains, restarts it.

### Which tunnel gets a query

The one with the longest domain that matches, so `t.example.com` also works next to `example.com`. Tunnels that are not enabled do not count. If the domain of a stopped tunnel is below that of another one, its queries go to the other one.

A VayDNS tunnel with several domains is still one `vaydns-server`, which gets each of them as a `-domain` option. The router has an entry for each domain, and sends the queries for all of them to this one server, so a client can use them for the same session.

The router passes on only standard queries, with names of at most 255 bytes. It drops everything else, also packets that are not DNS.

### What the router answers itself

| Query | Answer |
| --- | --- |
| For another domain, or for a stopped tunnel | `REFUSED`, as other DNS servers do. Without an answer, some resolvers stop asking for minutes |
| For a tunnel that has been down for more than 2 seconds | `REFUSED`. A shorter restart goes unnoticed, because resolvers ask again |
| For a name above the domain of a tunnel, such as `example.com` | The name has no records. Resolvers may remember that for 5 minutes |

Over UDP, it sends at most 1,000 refusals and 10,000 of the other answers per second.

### Many queries at once

The router has one UDP socket for each tunnel, or two for VayDNS, and needs no goroutine or socket for a query. It gives each query an ID of its own on the way to the tunnel, and puts the old one back into the answer.

- At most 65,536 queries for each tunnel wait for an answer, each for 5 to 6 seconds. Only when that many wait does a new one push out the oldest.
- A free ID is used again as late as possible. If an answer has a question in it, it must be the one of the query.
- Problems with single queries are logged at most once a minute for each kind.

### Source addresses for VayDNS

`vaydns-server` remembers what each network of resolvers can do, such as large answers or TCP. If all queries came from `127.0.0.1`, it would take all resolvers for one. So the router asks it from a loopback address of its own for each network, over UDP and TCP. A network is an IPv4 /24 or an IPv6 /48.

- The addresses are `127.A.B.1`, with A from 1 to 254. They are other ones after each start of the router.
- Up to 4,096 networks for each tunnel have one. A new one then gets the address of a network that has not asked for 10 minutes. If there is none, it shares `127.0.0.1`.

The router uses only `127.0.0.1` for DNSTT and Slipstream, and for VayDNS in these cases:

- `vaydns-server` is older than v0.4.1, or does not say its version. The router asks the program that the service of the tunnel names, so a new version counts once the tunnel has been restarted.
- The kernel is older than Linux 5.7.
- A firewall on the server lets only `127.0.0.1` through to the tunnel, see [Firewall rules](CONFIGURATION.md#firewall-rules).

It checks this for each VayDNS tunnel every 5 seconds, with queries from `127.255.0.1`, and logs changes.

### DNS over TCP

Resolvers ask over TCP when an answer over UDP is late or cut. Some, such as Knot Resolver, stop using a server for an hour or more after a short interruption if it does not answer there.

- A VayDNS tunnel gets such queries over TCP, if its `vaydns-server` accepts that. All other tunnels get them over UDP.
- At most 512 connections are open at once, each for up to 30 seconds after its last query. At the limit, the resolver with the most connections loses the one that has been idle the longest.
- The connection of a resolver stays open when a tunnel restarts.
- If another program has the TCP port, the router logs it and answers only over UDP.

## SOCKS proxy

`dnstm-socks` serves the built-in `socks` backend. It reads its address and its login from `config.json` when it starts. What it allows is in [SOCKS5 backend](CONFIGURATION.md#socks5-backend). It looks up a name itself, and checks the address that it then connects to, so a name that leads to a private address does not get through. Its log (`journalctl -u dnstm-socks`) does not name destinations.

### Shadowsocks through the proxy

Tunnels to a Shadowsocks backend with `block_private` connect out through the proxy:

- `ssserver` gets the proxy in its setting `outbound_proxy`. Versions before 1.25.0 would ignore that setting and connect directly, so DNSTM checks the version first.
- The proxy accepts a second login for that. It is derived from the normal one, because `ssserver` cannot take every password.
- The tunnel must not run while another program has the port of the proxy. So its unit belongs to `dnstm-socks` (`PartOf=`), and before each start, `dnstm socks check` waits until a program of the user `dnstm` listens on that port. If none does, systemd tries again every few seconds.

## Reverse tunnels

A [reverse tunnel](REVERSE.md) gives a restricted server a way out through another one. Both servers run a service `dnstm-reverse@<tag>`. A tag cannot contain an `@`, so no tunnel has a unit with such a name.

**On the restricted server,** the service takes the streams that the tunnel's `vaydns-server` delivers, and serves a SOCKS5 proxy on `127.0.0.1` for the programs there.

- It belongs to the tunnel's own unit `dnstm-<tag>`, which starts it (`Wants=`). The two stop and restart together (`PartOf=` in both). So only the tunnel's unit is enabled, and everything that acts on a tunnel acts on both.
- Before `vaydns-server` starts, `dnstm socks check` waits until the user `dnstm` listens on the port for the streams. Another program there would get the secret of the tunnel.

**On the way out,** the service runs `vaydns-client` as a child process, with all domains and resolvers of the [exit](CONFIGURATION.md#exits). It keeps 16 streams open in advance, and connects to the destinations.

- When it stops, it first says goodbye through the tunnel, so that a server that stands by takes over at once. systemd would otherwise end `vaydns-client` first, so the unit has `KillMode=mixed`.
- `reverse join` installs `vaydns-client`, in the same version as `vaydns-server`. Other servers do not have it.

**What `reverse status` shows** comes from the service, which writes it into `/run/dnstm-reverse@<tag>/state.json`. systemd deletes that folder when the service stops.

The protocol between the two servers is described in `internal/reverse/stream.go`.

## Changes to the server

Commands that change the server hold a lock on `/run/dnstm.lock` (flock), so two never work on the same configuration at once. A second one fails at once, and only upgrade steps wait. When `update` runs the new version, it passes the lock on with `DNSTM_LOCK_HELD=1`.

While services change, Ctrl-C, SIGTERM and a closed terminal have no effect until the command has finished and reported its result. So an SSH session that goes through one of the tunnels can break without harm.

A change of the mode or of the domains of a tunnel, `router switch` and `config load` first record the configuration, the units and which services run. If a step fails, or a service does not stay running for a few seconds, they put all of that back.

### Loading a configuration

`config load` works in four steps:

1. **Check.** It reads the file, fills in the defaults, and checks everything: settings, key files of your own, addresses. Up to here, nothing has changed. If the file has `exits`, it then installs `vaydns-client` if that is missing or too old.
2. **Keys.** It makes the keys and certificates that are missing. Existing ones are used again, never replaced.
3. **Apply.** It records the current state, stops the tunnels, removes the units of those that are not in the file, and writes the configuration and all units.
4. **Start and watch.** It starts everything, and looks whether it stays running. If step 3 or 4 fails, the recorded state comes back, and the folders made in step 2 are deleted.

The key folders of removed tunnels stay, in case the file was the wrong one. `uninstall` deletes them, or you delete them by hand.

`config validate` does only the checks of the file itself, not those of key files and addresses.

### Updating the programs

All tunnels of a transport share one program, and the admin may be connected through one of them. So `update` goes back if a tunnel does not work with a new program. It works in the folder `/usr/local/bin/.dnstm-update`, which exists only during an update:

1. **Download.** The new programs go into `new`. Nothing that runs has changed yet. `sshtun-user` is the exception: no service runs it, so it is replaced at once.
2. **Check.** The new `vaydns-server` gets the options of each VayDNS tunnel that runs, as systemd has them, together with `-check`. Then it only checks them, and opens no port. If it refuses one, or does not run at all, the old program stays. A tunnel is not checked if its command was changed with `systemctl edit` or has a variable, as systemd does not tell the exact options then. The other programs have no such check.
3. **Replace.** The old program gets a second name in `old`, which needs no space, and the new one takes its place with one rename. Then everything that uses it restarts.
4. **Watch.** As after other changes, the services must run 3 seconds later, and one that systemd had to start again also 8 seconds after that. If one does not that ran before the update, its programs come back from `old`, and everything that uses them and ran before the update restarts. For a Shadowsocks tunnel, these are `ssserver` and `slipstream-server`. On the way out of a reverse tunnel, `vaydns-client` must run too.
5. **Clean up.** The folder is deleted, and `versions.json` gets the new versions. For a program that stayed or came back, it keeps the old version and also gets an entry such as `"vaydns-server (did not work)": "v0.4.1"`. With it, the next `update` says that this version was tried before.

A tunnel that was stopped or kept crashing before the update does not count in steps 2 and 4. One that kept crashing, or that systemd has given up on, as it failed too often, is started again in step 3, because the new program may be the cure. If it still does not run, the new program stays, and the update ends with an error that names the tunnel.

If the folder is still there and no update runs, one was cut off, as by a power cut. Any command of `dnstm` that runs as root, except `uninstall`, then puts back what is in `old`. Until then, the tunnels use the new programs.

DNSTM itself does not go back, because its [upgrade steps](#upgrades) change the server. They run before the other programs are replaced, so what they write must work with the old ones too.

## Upgrades

Servers are upgraded in place. When a new DNSTM has to change what an older one has set up, it does so in **upgrade steps.** Each runs once, in order, and `/etc/dnstm/upgrade.json` records how many have run.

- `dnstm update` runs the steps of the new version right after it has updated DNSTM.
- Any other command of the installed `dnstm` that runs as root, except `uninstall`, runs the steps that are still missing. A step that fails is tried again by the next command, and those after it wait.
- A new installation records all steps as done.

What to do on a server is in [Upgrading](UPGRADING.md). The steps so far:

1. **The user `dnstm` gets a group of its own.** Without it, no service starts. It was missing on systems with `USERGROUPS_ENAB no`.
2. **Tunnels with a reserved tag get a new one.** A tunnel named `socks`, `dnsrouter`, `router`, `default`, `all` or `none` becomes `<tag>-tunnel`.
3. **The services match the mode.** In single mode, all tunnels but the active one are stopped and disabled, and so is the DNS router. In multi mode, the DNS router is enabled, so that it starts at boot. It is also started, unless all tunnels are down too.
4. **The built-in SOCKS proxy replaces microsocks,** on the same port and with the same login, or none.
5. **Programs without a record are added to `versions.json`,** so that `uninstall` removes them.
6. **Shadowsocks tunnels get new units.** Their log no longer names sites, and those with `block_private` run only while the SOCKS proxy does.
7. **Port 53 is opened for TCP too.**
8. **VayDNS tunnels with a client ID size of 2 accept 4 bytes too.** The option `-clientid-size 2` is taken out of their units.
9. **Reverse tunnels are in the configuration.** This step changes nothing. An older DNSTM sees from the number of steps that a newer one was here, and warns that it does not know all settings.
10. **Each tunnel sees only its own files in `/etc/dnstm`,** see [Services](#services). The tunnel programs get the mode `0711`, the units of the tunnels get the settings, and the tunnels that run, or that systemd has given up on, restart. If one does not run with the settings, it gets its old unit back, and the update names it.
