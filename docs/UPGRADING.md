# Upgrading

## From v0.8.0 or Later

```bash
sudo dnstm update            # List the updates
sudo dnstm update --force    # Install them
```

In the menu, choose Update. After updating itself, dnstm runs the new version's [upgrade steps](ARCHITECTURE.md#upgrades) and installs the binaries that version pins. It stays within the installed major version. See [Update Command](CLI.md#update-command) for the details.

VayDNS tunnels:

- **Update the clients too**, after the server. With v0.4.1 on both sides, open connections survive up to 2 minutes without a network or resolver, instead of 15 to 20 seconds. With an older server, connections of a `vaydns-client` v0.4.0 or later can break sooner on some networks. `vaydns-client` up to v0.2.9 still connects, except with the record types `a` and `aaaa`. But if a network keeps dropping the same packet, it can stand still for about two minutes, while newer ones go on within seconds.
- **Deprecated settings:** `dnstt_compat` and `clientid_size` work as before, but `tunnel add`, `config load` and `config validate` warn about them. See [what to do](CONFIGURATION.md#deprecated-vaydns-settings).
- **Client ID size:** new tunnels and those from before v0.8.1 accept 2 and 4 bytes, so their clients need no `-clientid-size`, and links leave it out. Clients that are set up already keep working. Tunnels added with v0.8.1 or v0.8.2 keep 4 bytes: `vaydns-client` before v0.3.0 needs `-clientid-size 4` for them, which `tunnel share` includes. `dnstm update --self` alone does not update vaydns-server: until then, tunnels without a size accept only 2 bytes.
- **Record types `a` and `aaaa`:** clients need `vaydns-client` v0.3.0 or later.
- **Other record types:** a tunnel with `txt` now answers clients with any type, except in dnstt-compat mode. So if a network blocks one, change only the client. The same goes for new tunnels with the other types, except `a`, and for older ones after the next `config load`, `router switch` or change of the mode.
- **KCP window of 64 or 128:** if you have set `kcp_window_size` because websites loaded slowly beside a download, remove it. With vaydns-server v0.4.1, it makes fast downloads slower, 64 much slower, and no longer helps if there are few queries per second. The update names the tunnels with less than 128. See [KCP Window](CONFIGURATION.md#kcp-window).
- **Settings that vaydns-server now refuses:** a tunnel of type `a` with an MTU below 730, or with its own address as `vaydns.fallback`, no longer starts. The update names those that were running. A stopped one fails later, when you start it or switch to it or to multi mode. Change them with `config export` and `config load`.

Reverse tunnels:

- **A way out now uses all its resolvers together,** instead of one after the other. It does so after the update, without a new link. `reverse status` no longer names the one in use. The log names a silent resolver, but only while another one works. Each resolver in the list now sees the tunnel's domain all the time; with an address or `tcp://` in it, everybody on the way does too. If you do not want that for one of them, remove the reverse tunnel and join again without it.
- **Update the restricted server first,** then the ways out. Up to v0.9.2, it cannot tell the resolvers apart: one that takes only small answers can then slow down the others, and if those stop, open connections can break.
- `dnstm update --self` alone does not update vaydns-client. Until then, a way out uses only its first resolver, and does not work if that one fails. `reverse status` says so. `dnstm reverse start -t <tag>` installs the new one.

dnstm now also answers DNS queries over TCP, in single mode only with a VayDNS tunnel, because some resolvers need that to find the server again after a short interruption. The upgrade opens TCP port 53 in the server's firewall, also if v0.8.1 left it closed or you closed it. If your hosting provider has a firewall of its own, allow TCP port 53 there too. Tunnels work without it.

In multi mode, the server now answers queries for unknown domains, and for tunnels that are stopped or down, with "refused". Before, it ignored them, and some resolvers then did not ask again for minutes when the tunnel was back. So somebody who scans for DNS servers can find yours more easily.

### Back to an older version

Remove the [reverse tunnels](REVERSE.md) first: versions before v0.9.0 do not know them. If you already went back:

- On the restricted server, the older version refuses most commands that change something: `unknown type reverse`. The other tunnels keep running; the reverse tunnel fails from the next restart on.
- On a way out, it drops `exits` from the config the first time it saves it. The service that is left fails every few seconds.

Update again, and a reverse tunnel that is still in the config works as before. If a way out has lost its `exits`, remove what is left with `dnstm reverse remove -t <tag> --force`, and join again.

To stay with the older version, take the reverse backend, its tunnel and `exits` out of the config and load it with `dnstm config load`. That also removes the services.

If you have VayDNS tunnels with another record type than `txt`, load the config with the older version in any case: until then, its vaydns-server answers only `txt`. If you have removed a `clientid_size` of 4, put it back first, otherwise clients with 4 bytes cannot connect.

## From v0.7.1

### 1. Back up

Going back to v0.7.1 is not supported: it cannot run the built-in SOCKS proxy, so tunnels to the `socks` backend would stop working. Take a snapshot of the server if you can. Otherwise, export the config and copy `/etc/dnstm`, since the export does not contain the tunnels' keys:

```bash
sudo dnstm config export -o backup.json
sudo cp -a /etc/dnstm /root/dnstm-backup
```

Both contain passwords, and the copy also contains private keys. Keep them private.

### 2. Update twice

```bash
sudo dnstm update --force   # 1: v0.7.1 installs the new dnstm
sudo dnstm update --force   # 2: the new dnstm runs its upgrade steps, then installs the binaries it pins
```

The first run is done by v0.7.1, which does not know about upgrade steps. Running `install.sh` on an installed server is the same as the first run. In the menu, choose Update, start `sudo dnstm` again when it closes, and choose Update once more.

Read the output of the second run: a step that fails is reported and retried by the next dnstm command, and the steps after it wait.

### 3. In multi mode, restart the router

```bash
sudo dnstm router restart
```

The DNS router otherwise keeps running v0.7.1's code until a reboot. This restarts the tunnels too, which disconnects their clients for a moment.

### 4. Check

```bash
sudo dnstm router status
sudo dnstm update            # Should find nothing more to install
```

### What changes on the server

[Upgrades](ARCHITECTURE.md#upgrades) lists the steps. The ones you are most likely to notice:

- **SOCKS proxy:** microsocks is replaced by the proxy built into dnstm, on the same port and with the same credentials, or none. It refuses destinations on the server and in private ranges, which microsocks allowed.
- **Your own SOCKS proxy:** if the `socks` backend had the address of a proxy of yours that is not on loopback, the upgrade replaces the address with the built-in proxy's. Add yours as a `custom` backend and point the tunnels to it.
- **Tunnel tags:** tunnels named `socks`, `dnsrouter`, `router`, `default`, `all` or `none` become `<tag>-tunnel`. Clients keep working; scripts need the new tag.
- **Single mode:** only the active tunnel keeps running.
- **Shadowsocks:** existing backends still let clients reach the server's own services. To stop that, turn on [`block_private`](CONFIGURATION.md#shadowsocks-backend).
- **VayDNS tunnels:** what clients need is [above](#from-v080-or-later).
- **SSH users:** if sshtun-user configured sshd, its fail2ban jail now works and bans an address after 5 failed logins in 10 minutes.

`tunnel share` now prints URLs in the format of [dnst-url-spec](https://github.com/net2share/dnst-url-spec) v1.0. Clients that import them need a version that reads it; tunnels already set up on clients are not affected.

The [v0.8.0 release notes](https://github.com/net2share/dnstm/releases/tag/v0.8.0) list every change, including those that can affect scripts.
