# Reverse Tunnels

A reverse tunnel gives the programs on a restricted server, one whose own connections to the internet are blocked or unreliable, a way out through another server. They **upload fast** through it, and download slowly.

For downloads, a direct tunnel is better: the restricted server is then the client of an ordinary tunnel, like any other computer.

| The restricted server needs | Use |
| --------------------------- | --- |
| Fast downloads, such as updates and images | A **direct tunnel.** Run `vaydns-client` on the restricted server, and connect to a tunnel server with free internet access, see [Client Setup](CLIENT.md#manual-setup) and the command in [VayDNS SOCKS](CLIENT.md#vaydns-socks). Uploads are slow. |
| Fast uploads, such as backups and files | A **reverse tunnel** |
| Both | Both at the same time. Each needs a domain of its own, and its proxy a port of its own. |
| A connection at all, because it cannot reach any DNS resolver itself | A **reverse tunnel** might help: the restricted server only has to answer the queries that arrive. |

Two servers take part in a reverse tunnel, both with dnstm:

- **The restricted server.** It runs a VayDNS tunnel and a SOCKS5 proxy for its own programs. Its port 53 must be reachable from the internet.
- **The way out.** A server with free internet access. It opens the tunnel through public DNS resolvers and makes the connections. It needs no domain and no open port.

It is the opposite of a direct tunnel, where clients go out through the server that runs it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/reverse-tunnel-dark.svg">
  <img src="images/reverse-tunnel-light.svg" alt="A program on the restricted server uses a SOCKS5 proxy on 127.0.0.1:1080. The proxy sends the traffic through vaydns-server and a DNS resolver to vaydns-client on the way out, which connects to the internet. The way out opens the tunnel.">
</picture>

## Setup

You need a domain whose NS record points to the restricted server, as for any tunnel (see [DNS Setup](../README.md#dns-setup)). Choose a short, neutral name: some networks block names that hint at a tunnel or a VPN. A short one also leaves more room for data in each query. Give the server's name no AAAA record.

Install dnstm on both servers first (`dnstm install`). If the restricted server cannot download it, install it on the other one first, and copy the programs from there. Both need the same type of processor:

```bash
cd /usr/local/bin && sudo scp dnstm dnstt-server slipstream-server ssserver vaydns-server sshtun-user root@SERVER:/usr/local/bin/
```

Then run `sudo dnstm install` on the restricted server. Once the tunnel works, update through it. The first update downloads the copied programs again, which can take half an hour. Do that in a root shell (`sudo -i`), as `sudo` itself would write the login to the system's log:

```bash
HTTPS_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080 dnstm update --force
```

**1. On the restricted server:**

```bash
sudo dnstm reverse add -d r.example.com
```

It creates the tunnel and the proxy, starts both, and prints the proxy's address with its login, the DNS records, the private link, and the command for the other server.

**2. On the server that becomes the way out,** run that command:

```bash
sudo dnstm reverse join 'dnst://...'
```

It downloads `vaydns-client` if needed, starts the service, and says whether the tunnel works, or what is wrong.

**3. Try it** on the first server, with the address that it printed:

```bash
ALL_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080 curl https://example.com
```

With `curl -x`, other users of the server could see the login in the process list.

In the menu, both are under Reverse tunnels: "This server is restricted" and "This server is the way out".

If dnstm already runs another tunnel on the restricted server, the two run together only in [multi mode](../README.md#multi-tunnel-mode). The menu offers the switch; on the command line, run `dnstm router mode multi`. For the way out, the mode does not matter.

## Using the Proxy

The proxy is SOCKS5 on `127.0.0.1`, for programs on the server itself. The settings below also work with the SOCKS5 proxy of a direct tunnel, which is better for large downloads. Its port is 1080, or the next free one; `--proxy-port` sets another.

It needs a login, which `reverse add` generates. `dnstm reverse status -t <tag>` shows the whole address again:

```
socks5h://USER:PASSWORD@127.0.0.1:1080
```

The login is there because not only programs of the server can reach `127.0.0.1`: people with an SSH tunnel account on it can too, and so can users of another proxy there that allows local addresses. Without a login, they would go out through the other server. A program that cannot log in to a SOCKS proxy cannot use this one directly.

To change the login or the port, edit `user`, `password` and `proxy` of the [reverse backend](CONFIGURATION.md#reverse-backend) with `config export` and `config load`. The link stays the same. If you empty both `user` and `password`, the proxy asks for none, and everybody who can connect to `127.0.0.1` on this server gets out through the other one.

Write `socks5h`, not `socks5`, where a program knows both. With `socks5h`, the way out looks up the names. With `socks5`, the program looks them up itself, on the restricted server, where the answers may be wrong.

**curl, and programs that read these variables:**

```bash
export ALL_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080
export HTTPS_PROXY=$ALL_PROXY HTTP_PROXY=$ALL_PROXY
export NO_PROXY=localhost,127.0.0.1
```

**apt**, in `/etc/apt/apt.conf.d/90proxy`, which only root needs to read (`chmod 600`):

```
Acquire::http::Proxy "socks5h://USER:PASSWORD@127.0.0.1:1080";
Acquire::https::Proxy "socks5h://USER:PASSWORD@127.0.0.1:1080";
```

**git**, for `https://` repositories:

```bash
git config --global http.proxy socks5h://USER:PASSWORD@127.0.0.1:1080
```

**Docker**, to pull images: run `systemctl edit docker`, add these lines, and run `systemctl restart docker`. Docker lets the proxy look up the names with `socks5` too. Every user with a shell on the server can read this file, and so the login.

```ini
[Service]
Environment=HTTPS_PROXY=socks5://USER:PASSWORD@127.0.0.1:1080
Environment=HTTP_PROXY=socks5://USER:PASSWORD@127.0.0.1:1080
```

Programs inside containers reach the proxy only with `--network host`, as it listens on `127.0.0.1` of the server.

**Xray**, as an outbound. Send only TCP there; the proxy does not carry UDP.

```json
{
  "tag": "way-out",
  "protocol": "socks",
  "settings": {
    "servers": [{ "address": "127.0.0.1", "port": 1080, "users": [{ "user": "USER", "pass": "PASSWORD" }] }]
  }
}
```

## Several Servers as the Way Out

Several servers can join with the same link. One of them is in use: the first that connected. The others stand by, so that websites see one address.

- If the one in use is stopped with dnstm, updated or restarted, another takes its place at once. If it fails, that takes about 5 seconds.
- Connections that are open then break, and programs must connect again. If the server in use has failed, they can also stand still for up to 2 minutes before that.
- When the first server returns, it stands by. dnstm does not switch back by itself.
- After heavy use, a resolver can stop answering for a domain for some minutes, and then for all of these servers at once, also for other tunnels with names below the same domain. Each of them goes on through its other resolvers, so give every one at least two, from different providers, as in the default.

A way out sends about 3 DNS queries a second also while nobody uses it, to keep the tunnel open. That is some 230,000 a day.

`dnstm reverse status -t <tag>` on the restricted server lists the servers by number, and says which one is in use. The same command on a way out shows its own number. A server gets a new number each time its service starts.

## Speed

Data is fast only in one direction of a DNS tunnel, and here that is out of the restricted server. So its programs **upload fast and download slowly**. Between two real servers, through public resolvers, we measured 160 to 450 kB/s for uploads and 20 to 40 kB/s for downloads. A download of 100 MB takes an hour or more. Small requests take a fraction of a second. For web requests, packages and messages that is enough; for large downloads, use a direct tunnel.

## Limits

- TCP only: no UDP, so no QUIC, and no ping.
- Websites see the address of the way out.
- A connection on which nothing is sent for 10 minutes is closed. For SSH, set `ServerAliveInterval 60`.
- The way out refuses connections to itself and to private networks.
- Only VayDNS carries a reverse tunnel.

## The Private Link

The link holds the domain, the tunnel's public key and a secret. **Keep it private, like a password.** Whoever has it can join as a way out, and then sees where the server's programs connect to, and the contents of connections that are not encrypted.

With the link in the command, `sudo` writes it to the system's log of that server, the shell keeps it in its history, and other users can see it in the process list while the command runs. If others use the server that joins, put `-` in place of the link, and the command asks for it. Paste it as one line then: the shell would take further lines as commands, and keep them in its history.

```bash
sudo dnstm reverse join -
```

`dnstm reverse share -t <tag>` prints the link again.

To replace the link, for example because somebody else has seen it, make the reverse tunnel again. It gets a new key, a new secret and a new login for the proxy:

```bash
# On the restricted server
sudo dnstm reverse remove -t <tag> --force
sudo dnstm reverse add -t <tag> -d r.example.com

# On each way out
sudo dnstm reverse remove -t <tag> --force
sudo dnstm reverse join 'dnst://...'       # the new link
```

## The Server That Is the Way Out

All connections of the other server's programs come from this server's address, so use one whose owner and provider allow that.

### Resolvers

It uses Google's resolver (`8.8.8.8`) and Cloudflare's (`1.1.1.1`) together, for one tunnel. If one of them fails, the tunnel goes on through the other one, and open connections stay open. For that, the other one has to take DNS names of up to 253 characters, as these two do; if yours do not, set `max_qname_len` of the [exit](CONFIGURATION.md#exits) to 101 or less. `--resolver` sets others, at most 5:

```bash
sudo dnstm reverse join 'dnst://...' --resolver 9.9.9.9 --resolver tls://1.1.1.1
```

- A resolver is an address (UDP), or one with `tcp://`, `tls://` (DNS over TLS) or an `https://` URL (DNS over HTTPS). To change them later, remove the reverse tunnel and join again with the same link.
- The order does not matter. `vaydns-client` measures them all the time, and the good ones get the queries, see [Several resolvers](https://github.com/net2share/vaydns/blob/main/docs/resolvers.md#several-resolvers) of VayDNS.
- `dnstm reverse logs -t <tag>` says which ones work, and names one that goes silent while another one works.
- Take different providers: a limit can count for all addresses of one together.
- Google can stop answering for some minutes if it gets many DNS queries. So if one of them is Google's, each resolver gets at most 700 per second. With more than one of Google's, all resolvers together get 700, so take only one.
- Each resolver sees the domain of the tunnel. With an address or `tcp://` in the list, everybody on the way does too.

## If It Does Not Work

`dnstm reverse status -t <tag>` works on both sides.

| Status                | Meaning                                                                                    |
| --------------------- | ------------------------------------------------------------------------------------------ |
| **Connected**         | It works. After a failure, this can stay for up to 2 minutes: the tunnel waits for the network to come back |
| **Not connected**     | The services run, but there is no tunnel. The way out says why                             |
| **Starting**          | The service has just begun                                                                 |
| **Stopped**           | `dnstm reverse start -t <tag>` starts it. In single mode only the active tunnel runs: `dnstm router switch -t <tag>` makes this one active |
| **Failing**           | A service does not stay running; see `dnstm reverse logs -t <tag>`                         |

`dnstm reverse list` can also show one as "not in the config". Only its service is left, for example because an older dnstm changed the config: `dnstm reverse remove -t <tag> --force` removes it.

If the way out reports "no answer from the other server", check:

1. The other server: does `dnstm reverse status` there show its services as running? In single mode, is this tunnel the active one?
2. The DNS records. `dig +trace NS r.example.com` must show a line like `r.example.com. 300 IN NS ns.example.com.`, and `dig A ns.example.com` the address of that server. A plain `dig NS r.example.com` shows nothing, even when all is right.
3. The other server's firewall, and that of its provider: UDP port 53 must be open, and TCP port 53 should be. Some resolvers get large answers only over TCP: without it, open connections can break when such a resolver is the only one left.
4. The resolvers: try others with `--resolver`. `dnstm reverse logs -t <tag>` names a silent one only while another one works. If no answer comes through any of them, also because the other server is down, it gives only the reason. Some resolvers drop long names: then set `max_qname_len` of the exit to 101 or less on the way out, see [Exits](CONFIGURATION.md#exits).

The logs never name the sites that programs connect to.
