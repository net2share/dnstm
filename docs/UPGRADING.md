# Upgrading

How to update a server, and what else you have to do. It depends on the version that you have now, which `dnstm --version` shows:

| You have | Read |
| --- | --- |
| v0.9.4 | [How to update](#how-to-update), nothing else |
| v0.9.3 | [From v0.9.3](#from-v093) |
| v0.9.0, v0.9.1 or v0.9.2 | [From v0.9.x](#from-v09x), and then [From v0.9.3](#from-v093). One update is enough for both |
| v0.8.0, v0.8.1 or v0.8.2 | [From v0.8.x](#from-v08x), and then [From v0.9.x](#from-v09x) and [From v0.9.3](#from-v093) |
| v0.7.1 | [From v0.7.1](#from-v071) first: back up, and update twice |

## How to update

```sh
sudo dnstm update            # List the updates
sudo dnstm update --force    # Install them
```

Or choose Update in the menu.

- DNSTM updates itself first, and then the tunnel programs. What has changed restarts, which disconnects clients for a moment. They come back by themselves.
- Your settings, keys and links stay valid.
- **Update `vaydns-client`** on your devices to v0.4.3 if you can. Answers then come sooner while something is uploaded, and the client sends fewer queries while it gets no answers. Older clients work as before.
- **A VayDNS tunnel can now have [several domains](CONFIGURATION.md#several-domains),** which clients with v0.4.3 use at once. You need not do anything: your tunnels keep the domain that they have.
- If a running tunnel does not work with its new program, the old one stays or comes back, and the update ends with an error that names the tunnel. Correct the tunnel, and update again.
- **If you use [SSH Tunnel Users](CLI.md#ssh-tunnel-users):** Unix socket, agent and X11 forwarding and `ssh -w` are off for tunnel users after the update, even if the server allows them for other users. If your tunnel users need one of them, add its setting at the end of `99-tunnel-password.conf` (users with a password) or `99-tunnel-key.conf` (users with a key) in `/etc/ssh/sshd_config.d`, and run `sudo sshtun-user configure --refresh`.
- **If several tunnels share a registered domain,** such as `t.example.com` and `u.example.com`, they go on running in multi mode as before. But DNSTM now advises against it, and names them in `tunnel list` and `tunnel status`. [A registered domain for each tunnel](CLI.md#a-registered-domain-for-each-tunnel) says why.
- **All tunnels that run restart,** VayDNS tunnels twice, when you come from v0.9.4 or older, because their services change: each tunnel now sees only its own files in `/etc/dnstm`.
- **If you have changed a tunnel with `systemctl edit`** so that it uses another file in `/etc/dnstm`, such as a script: move your file to another place, such as `/usr/local/lib`. Until then, a tunnel that runs during the update keeps its old service, without this protection, and `config load` and a change of the mode can fail. They then go back to what ran before. A tunnel that is stopped during the update does not start until you have moved the file.
- Do not use `--self` for an upgrade. It leaves the old tunnel programs in place, and the new DNSTM needs the new ones for some things.
- It never installs a new major version, such as 1.0 from 0.x.

More about the command is in [Commands](CLI.md#update-command). What is new in each version, and what changes for scripts, is in the notes on the [releases page](https://github.com/net2share/dnstm/releases).

## From v0.9.3

The update brings VayDNS v0.4.3. All tunnels that run, the DNS router and the SOCKS proxy restart.

- **Very slow networks:** with the new server alone, uploads get through that broke off before, and a download goes on sooner after an outage. This is for clients with v0.4.1 or later.
- **Clients** with v0.4.1 or later need no update for this, and nobody needs a new link. Older clients work as before, but should be updated to profit fully.
- **Queue settings:** `queue_size`, `kcp_window_size` and `queue_overflow` work as before, but are deprecated. The update names the tunnels that have them. Remove them when you can: [Deprecated VayDNS settings](CONFIGURATION.md#deprecated-vaydns-settings).
- **If this server is the way out of a reverse tunnel:** each DNS resolver now gets at most 700 queries a second, whichever it is. With the default resolvers, nothing changes. If your list has two addresses of one provider, such as `8.8.8.8` and `8.8.4.4`, they now get 700 each. That can be too much for the provider, so [take only one of them](REVERSE.md#resolvers).

## From v0.9.x

This part is for v0.9.0, v0.9.1 and v0.9.2. The update to v0.9.3 brings VayDNS v0.4.1. VayDNS tunnels, reverse tunnels, Shadowsocks tunnels with `block_private`, the DNS router and the SOCKS proxy restart.

1. **Open port 53 for TCP too,** not only for UDP, if your hosting provider has a firewall of its own. Some resolvers need it to keep connections open when another resolver fails, and some large ones are much slower without it.
2. **Update the server.** With a [reverse tunnel](REVERSE.md), update the restricted server first, and then the servers that are a way out.
3. **Then update `vaydns-client`** to v0.4.3 on your devices. Older clients keep working. But only with v0.4.1 or later on both sides, open connections survive up to 2 minutes without a network or resolver, if the website or program at the other end waits as well.
4. **Take out a small KCP window.** If you have set `kcp_window_size` to 64 or 128, or a `queue_size` below 256, remove it. With VayDNS v0.4.1, it makes fast downloads slower. The update names these tunnels. See [KCP Window](CONFIGURATION.md#kcp-window).

**If this server is the way out of a reverse tunnel:** it now uses all its resolvers together, without a new link. So each resolver in its list sees the domain of the tunnel all the time. With a plain address or `tcp://` in the list, everybody on the way sees it too. If you do not want that for one of them, [remove the reverse tunnel and join again](REVERSE.md#resolvers) without it.

If you have updated with `--self` only, the way out still uses only its first resolver, and the tunnel does not work if that one fails. `sudo dnstm reverse start -t TAG` installs the new `vaydns-client`.

## From v0.8.x

This part is for v0.8.0, v0.8.1 and v0.8.2. Do what it says, and then also what [From v0.9.x](#from-v09x) and [From v0.9.3](#from-v093) say. One update is enough for all.

**Before the update,** look at your VayDNS tunnels. These no longer start with the new version. Change them with `sudo dnstm config export` and `sudo dnstm config load`:

- a tunnel with the record type `a` and an MTU below 730: set `vaydns.mtu` to 730 or more.
- a tunnel that has its own address as `vaydns.fallback`: remove the fallback, or change it.

If you have missed one that runs, the update names it and keeps the old `vaydns-server`, so all VayDNS tunnels go on running. Change the tunnel, and then run `sudo dnstm update --force` again. A stopped one does not hold the update back. It fails later, when you start it, switch to it or switch to multi mode.

**Clients:**

- **Record types `a` and `aaaa`:** update the clients at the same time as the server. They need `vaydns-client` v0.3.0 or later.
- **All others** keep working, and need no new settings. Update them soon after the server: before v0.3.0, a client can stand still for about two minutes if a network keeps dropping the same packet. Do not update them before the server, because new clients lose connections sooner with an old server on some networks.
- **Tunnels that you added with v0.8.1 or v0.8.2** still accept only client IDs of 4 bytes. So clients before v0.3.0 still need `-clientid-size 4` for them, which the link contains. Older tunnels accept 2 and 4 bytes after the update, if you have not set a size yourself.

**Good to know:**

- **Deprecated settings:** `dnstt_compat` and `clientid_size` still work, but DNSTM warns about them. See [what to do](CONFIGURATION.md#deprecated-vaydns-settings).
- **Record types:** if a network blocks a type, you can now choose another one on the client alone. Tunnels with `txt` answer all types right after the update. Those with `cname`, `aaaa`, `mx`, `ns` or `srv` do so after the next `config load`, `router switch` or change of the mode. Tunnels with `a` and those with `dnstt_compat` answer only their own type.
- **TCP port 53:** from v0.8.0 and v0.8.1, the update opens it in the firewall of the server, also if you had closed it.
- **DNS router:** in multi mode, the server now answers "refused" for unknown domains and for tunnels that do not run. Before, it did not answer. So somebody who scans for DNS servers can find yours more easily.

## From v0.7.1

Everything in [From v0.8.x](#from-v08x), [From v0.9.x](#from-v09x) and [From v0.9.3](#from-v093) is for you too. Read them first.

### 1. Back up

Going back to v0.7.1 is not supported: it cannot run the built-in SOCKS proxy, so tunnels to the `socks` backend would stop working. Take a snapshot of the server if you can. Otherwise, export the config and copy `/etc/dnstm`, because the export does not contain the keys of the tunnels:

```sh
sudo dnstm config export -o backup.json
sudo cp -a /etc/dnstm /root/dnstm-backup
```

Both contain passwords, and the copy also contains private keys. Keep them private.

### 2. Update twice

```sh
sudo dnstm update --force   # 1: v0.7.1 installs the new DNSTM
sudo dnstm update --force   # 2: the new DNSTM changes the server, and installs the new tunnel programs
```

In the menu, choose Update, start `sudo dnstm` again when it closes, and choose Update once more. If you run `install.sh` on a server that has DNSTM, that counts as the first run only.

Read the output of the second run. If a step has failed, it says so. The next `dnstm` command tries it again, and the steps after it wait until then.

### 3. In multi mode, restart the router

Otherwise, the DNS router runs the old version until the next reboot. This also restarts the tunnels, which disconnects their clients for a moment.

```sh
sudo dnstm router restart
```

### 4. Check

```sh
sudo dnstm router status
sudo dnstm update            # Should find nothing more to install
```

### What changes on the server

- **SOCKS proxy:** the proxy built into DNSTM takes the place of microsocks, on the same port and with the same login, or none. It refuses addresses on the server and in private networks, which microsocks allowed.
- **Your own SOCKS proxy:** if the `socks` backend had the address of a proxy of yours that is not on `127.0.0.1`, the built-in proxy takes its place. Add yours as a `custom` backend, and let the tunnels use that.
- **Names of tunnels:** tunnels named `socks`, `dnsrouter`, `router`, `default`, `all` or `none` get `-tunnel` at the end, such as `socks-tunnel`. Clients keep working, but scripts need the new name.
- **Single mode:** only the active tunnel keeps running.
- **Shadowsocks:** existing backends still let clients reach services on the server itself. To stop that, turn on [`block_private`](CONFIGURATION.md#shadowsocks-backend).
- **SSH Tunnel Users:** if you have set them up with `dnstm ssh-users`, their fail2ban jail now works. It bans an address after 5 failed logins in 10 minutes.
- **Links:** `tunnel share` prints them in another format, [dnst-url-spec](https://github.com/net2share/dnst-url-spec). Programs that read links need a version that knows it. Clients that are set up keep working.

[Upgrades](ARCHITECTURE.md#upgrades) lists all steps. The notes of v0.8.0 on the [releases page](https://github.com/net2share/dnstm/releases) list every change, also those that can affect scripts.

## Back to an older version

`dnstm update` never installs an older version. It only puts back a tunnel program that did not work right after the update, see [Commands](CLI.md#update-command). If you have to go back to an older DNSTM, you put the file of the older release in its place yourself. Going back to v0.7.1 is [not supported](#1-back-up).

**From v0.9.x to v0.8.x,** do this with the newer version, before you replace the file:

1. Remove the [reverse tunnels](REVERSE.md). Versions before v0.9.0 do not know them.
2. If you have removed a `clientid_size` of 4 from a tunnel, put it back. Tunnels without this setting, also those that you have added with v0.9.x, accept only client IDs of 2 bytes then: take `-clientid-size 4` out of the commands of their clients.

Then download the file for your server from the [releases page](https://github.com/net2share/dnstm/releases), put it in place, and load the configuration once with the older version:

```sh
sudo install -m 755 dnstm-linux-amd64 /usr/local/bin/dnstm
sudo dnstm config export -o c.json
sudo dnstm config load c.json
sudo rm c.json
```

If the older version is v0.9.4 or older and you keep your `vaydns-server`, run `sudo chmod 755 /usr/local/bin/vaydns-server` before that, and then `sudo dnstm router restart`. Otherwise, the router of the older version cannot see which VayDNS it is, and VayDNS takes all resolvers for one. When you later update again, load the configuration once more with `config export` and `config load`. Otherwise, the tunnels go on seeing all files in `/etc/dnstm`.

If you have put back an older `vaydns-server` as well, clients of tunnels with another record type than `txt` may not connect before that.

**If a tunnel has [several domains](CONFIGURATION.md#several-domains),** v0.9.4 and older use only the first one, and drop the others from the config when they save it. That also holds for a way out. When you later update again, add the others with `sudo dnstm tunnel domain add`, and on a way out, join again with the link.

**If you have gone back and still have reverse tunnels:**

- On the restricted server, the older version refuses most commands that change something, with `unknown type reverse`. The other tunnels keep running. The reverse tunnel fails from the next restart on.
- On a way out, the older version drops `exits` from the config the first time it saves it. The service that is left fails every few seconds.

To repair that, update again. A reverse tunnel that is still in the config then works as before. If a way out has lost its `exits`, remove what is left with `sudo dnstm reverse remove -t TAG --force`, and join again.

To stay with the older version, take the reverse backend, its tunnel and `exits` out of the config, and load it with `sudo dnstm config load`. That also removes the services.
