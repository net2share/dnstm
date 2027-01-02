# Reverse tunnels

A server on a restricted network can use the free internet of another server in two ways: with a direct tunnel or with a reverse tunnel. This page helps you choose, and then sets up a reverse tunnel.

## Which one do you need?

| The restricted server needs | Use |
| --- | --- |
| Internet access with fast downloads, for example for updates and images | A **direct tunnel.** Set up [a normal tunnel](../README.md#quick-start) on a server with free internet access, and run `vaydns-client` on the restricted server, see [Client setup](CLIENT.md). Uploads are slow. |
| Fast uploads, for example of backups and files | A **reverse tunnel.** Downloads are slow. |
| Both | Both at the same time. Each needs a domain of its own, and should have [a registered domain of its own](CLI.md#a-registered-domain-for-each-tunnel). |
| A connection at all, because it cannot reach any DNS resolver itself | A **reverse tunnel** might help: the restricted server then only has to answer the queries that arrive. |

If you are unsure, begin with a direct tunnel.

## How a reverse tunnel works

Two servers take part, both with DNSTM:

- **The restricted server** runs a VayDNS tunnel, and a SOCKS5 proxy for its own programs.
- **The way out** is a server with free internet access. It opens the tunnel through public DNS resolvers, and connects to the internet for these programs.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/reverse-tunnel-dark.svg">
  <img src="images/reverse-tunnel-light.svg" alt="A program on the restricted server uses a SOCKS5 proxy on 127.0.0.1:1080. The proxy sends the traffic through vaydns-server and DNS resolvers to vaydns-client on the way out, which connects to the internet. The way out opens the tunnel.">
</picture>

## What you need

- **Root access** on both servers, and a system that DNSTM [supports](../README.md#requirements).
- **A domain** of which you can change the DNS records. The way out needs none.
- **Port 53 of the restricted server,** open from the internet for UDP and TCP. DNSTM opens it in the firewall of the server itself. If the hosting provider has a firewall of its own, open it there too. The way out needs no open port.
- **Permission for the way out:** all connections of the restricted server's programs come from its address. Use a server whose owner and provider allow that.

## Set it up

Steps 3 and 4 are also in the menu: run `sudo dnstm`, and choose Reverse tunnels → This server is restricted, or → This server is the way out.

### 1. Set the DNS records

At the provider of your domain, add these two records, with the address of the **restricted** server instead of `203.0.113.2`:

| Type | Name | Value |
| --- | --- | --- |
| A | `ns.example.com` | `203.0.113.2` |
| NS | `r.example.com` | `ns.example.com` |

- If `ns.example.com` already belongs to another server, take another name in both records, such as `ns2.example.com`.
- If another tunnel uses a name below `example.com`, on this server or on another one, take another registered domain for this one, such as `r.example.net`. See [A registered domain for each tunnel](CLI.md#a-registered-domain-for-each-tunnel).
- Choose a short, neutral name like `r` for the tunnel. Some networks block names that hint at a tunnel or a VPN, and a short name leaves more room for data.
- Add no AAAA record for the name of the server.

### 2. Install DNSTM on both servers

Do it as in the [Quick start](../README.md#2-install-dnstm-on-the-server).

**If the restricted server cannot download it,** install DNSTM on the other server first, and copy the programs from there. Both servers need the same type of processor. Run this on the other server, with the address of the restricted one instead of `SERVER`. You need a login as root there.

```sh
cd /usr/local/bin
sudo scp dnstm dnstt-server slipstream-server ssserver vaydns-server sshtun-user root@SERVER:/usr/local/bin/
```

On 386 and armv7, leave out `dnstt-server`, `slipstream-server` and `ssserver`, which do not exist for them. Then run this on the restricted server:

```sh
sudo dnstm install
```

### 3. Create the tunnel on the restricted server

**If DNSTM already runs another tunnel there,** switch to [multi mode](../README.md#one-tunnel-or-several) first. Otherwise the new tunnel is added, but does not run. The switch disconnects the clients of the running tunnel for a moment, and also starts tunnels that you have stopped. The menu offers this switch by itself. On the way out, the mode does not matter.

```sh
sudo dnstm router mode multi
```

Now create the reverse tunnel. `my-reverse` is a name of your choice:

```sh
sudo dnstm reverse add -t my-reverse -d r.example.com
```

It starts the tunnel and the proxy. Then it prints the address of the proxy with its login, the DNS records, the private link, and the command for the other server. The records that it prints always begin with `ns`: if you have taken another name in step 1, keep yours.

### 4. Connect the way out

**The link is like a password.** If other people use the way out too, do not write it into the command. Join in the menu, or as in [The private link](#the-private-link).

On the server with free internet access, run the command that step 3 has printed:

```sh
sudo dnstm reverse join 'dnst://...'
```

It downloads `vaydns-client` if needed, and starts the service. Then it says within about 20 seconds whether the tunnel works, or what is wrong.

### 5. Try it

On the restricted server, with the address of the proxy from step 3:

```sh
ALL_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080 curl https://wtfismyip.com/text
```

It prints the address of the way out. Do not use `curl -x` or `--proxy` for this: other users of the server could see the login in the process list.

### If you copied the programs: update through the tunnel

From now on, the restricted server can update through the tunnel. The first update downloads the copied programs again, which can take half an hour.

Do it in a root shell, which `sudo -i` opens. With `sudo` in front of the command, the login would be written to the log of the system.

```sh
HTTPS_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080 dnstm update --force
```

## Use the proxy

The proxy is for programs on the restricted server itself. It listens on `127.0.0.1`, on port 1080 or the next free one. To choose the port yourself, add `--proxy-port` to `reverse add`. This shows the whole address with the login again:

```sh
sudo dnstm reverse status -t my-reverse
```

- **Write `socks5h`, not `socks5`,** where a program knows both. With `socks5h`, the way out looks up the names of websites. With `socks5`, the program looks them up on the restricted server, where the answers may be wrong.
- **Programs need to log in.** One that cannot log in to a SOCKS5 proxy cannot use this one.
- **To change the login or the port,** change `user`, `password` and `proxy` of the [reverse backend](CONFIGURATION.md#reverse-backend), as in [Change a setting](CONFIGURATION.md#change-a-setting). The link stays the same.
- **Do not turn the login off** by emptying `user` and `password`. Everybody who can connect to `127.0.0.1` on this server could then use the way out, for example people with an SSH tunnel account.

The settings below also work with a direct tunnel to a SOCKS backend, which is better for large downloads. Use the port of `vaydns-client` then, `7000` in our examples, and the login from the link of that tunnel.

**curl, and programs that read these variables:**

```sh
export ALL_PROXY=socks5h://USER:PASSWORD@127.0.0.1:1080
export HTTPS_PROXY=$ALL_PROXY HTTP_PROXY=$ALL_PROXY
export NO_PROXY=localhost,127.0.0.1
```

**apt:** write this into `/etc/apt/apt.conf.d/90proxy`, and make the file readable only for root with `sudo chmod 600 /etc/apt/apt.conf.d/90proxy`:

```txt
Acquire::http::Proxy "socks5h://USER:PASSWORD@127.0.0.1:1080";
Acquire::https::Proxy "socks5h://USER:PASSWORD@127.0.0.1:1080";
```

**git,** for `https://` repositories: write this into `~/.gitconfig`:

```ini
[http]
    proxy = socks5h://USER:PASSWORD@127.0.0.1:1080
```

**Docker,** to pull images: run `sudo systemctl edit docker`, add these lines, and run `sudo systemctl restart docker`. Here, `socks5` is right: Docker lets the proxy look up the names with it too. Every user with a shell on the server can read this file, and so the login.

```ini
[Service]
Environment=HTTPS_PROXY=socks5://USER:PASSWORD@127.0.0.1:1080
Environment=HTTP_PROXY=socks5://USER:PASSWORD@127.0.0.1:1080
```

Programs inside containers reach the proxy only with `--network host`.

**Xray,** as an outbound. Send only TCP there.

```json
{
  "tag": "way-out",
  "protocol": "socks",
  "settings": {
    "servers": [{ "address": "127.0.0.1", "port": 1080, "users": [{ "user": "USER", "pass": "PASSWORD" }] }]
  }
}
```

## Speed and limits

Between two real servers, through public resolvers, we measured 160 to 450 kB/s for uploads and 20 to 40 kB/s for downloads. So a download of 100 MB takes 40 minutes or more. Small requests take a fraction of a second. That is enough for web requests, packages and messages.

- It carries only TCP: no UDP, so no QUIC, and no ping.
- Websites see the address of the way out.
- A connection on which nothing is sent for 10 minutes is closed. For SSH, set `ServerAliveInterval 60`.
- The way out refuses connections to itself and to private networks.
- About 2,000 connections can be open at the same time, or fewer if one of the servers has less than 512 MB of memory.
- A way out sends about 3 DNS queries a second also while nobody uses it, to keep the tunnel open. That is some 230,000 a day.

## Manage a reverse tunnel

These commands work on both servers, except `share`. In the menu, each reverse tunnel has a page with the same entries.

```sh
sudo dnstm reverse list                            # All reverse tunnels of this server
sudo dnstm reverse status -t my-reverse            # Does it work? If not, why?
sudo dnstm reverse logs -t my-reverse              # Its log. It never names the sites that programs connect to
sudo dnstm reverse start -t my-reverse             # Start it, or restart it
sudo dnstm reverse stop -t my-reverse              # Stop it. It stays off after a reboot
sudo dnstm reverse remove -t my-reverse --force    # Remove it
sudo dnstm reverse share -t my-reverse             # Print the link again, only on the restricted server
```

All flags are in [Commands](CLI.md#reverse-tunnel-commands). To give the tunnel more domains, see [Several domains](#several-domains).

## The private link

The link holds the domain or domains, the public key of the tunnel and a secret. **Keep it private, like a password.** Whoever has it can become a way out, and then sees where the programs of the restricted server connect to, and the content of connections that are not encrypted.

**If other people use the server that joins,** join in the menu, or put `-` in place of the link. The command then asks for it. Otherwise, `sudo` writes the link to the log of the system, the shell keeps it in its history, and other users can see it in the process list.

```sh
sudo dnstm reverse join -
```

Paste the link as one line. The shell would take further lines as commands, and keep them in its history.

**To replace the link,** for example because somebody else has seen it, make the reverse tunnel again. It gets a new key, a new secret and a new login for the proxy, so change the login in your programs too. If you have used options such as `--proxy-port` or `--resolver`, give them again. Also add [further domains](#several-domains) again, before you share the link.

On the restricted server:

```sh
sudo dnstm reverse remove -t my-reverse --force
sudo dnstm reverse add -t my-reverse -d r.example.com
```

On each way out, with the new link:

```sh
sudo dnstm reverse remove -t my-reverse --force
sudo dnstm reverse join 'dnst://...'
```

## Resolvers

The way out sends its queries through DNS resolvers, and uses all of them together for one tunnel. Without a choice of yours, these are Google's (`8.8.8.8`) and Cloudflare's (`1.1.1.1`). If one of them fails, the tunnel goes on through the other one, and open connections stay open.

To use others, give them with `--resolver`, at most 5:

```sh
sudo dnstm reverse join 'dnst://...' --resolver 9.9.9.9 --resolver tls://1.1.1.1
```

To change them later, remove the reverse tunnel on the way out, and join again with the same link.

- **Kinds:** an address alone means plain DNS over UDP. Put `tcp://` before it for TCP, or `tls://` for DNS over TLS. For DNS over HTTPS, give the `https://` URL.
- **Take at least two, from different providers.** After heavy use, a resolver can stop answering for some minutes, for all tunnels below the same [registered domain](CLI.md#a-registered-domain-for-each-tunnel) and for all servers that are a way out. The tunnel then goes on through the others. A limit can also count for all addresses of one provider together.
- **The order does not matter.** `vaydns-client` measures them all the time, and the good ones get the queries, see [Several resolvers](https://net2share.com/vaydns/resolvers/#several-resolvers) of VayDNS. `sudo dnstm reverse logs -t my-reverse` says which ones work.
- **Each resolver gets at most 700 queries per second,** for all domains of the tunnel together, as one that gets very many can stop answering for some minutes. Two addresses of one provider get 700 each, which can be too many for it, so take only one.
- **Long names:** all your resolvers should take DNS names of up to 253 characters, as the ones above do. If one does not, set `max_qname_len` of the [exit](CONFIGURATION.md#exits) to 101 or less.
- **Who sees the domain:** each resolver sees the domain of the tunnel, or all of them if it has several. With a plain address or `tcp://` in the list, everybody on the way sees it too.

## Several domains

Like every VayDNS tunnel, a reverse tunnel can have up to 8 domains. The way out uses all of them at once, so if one is blocked, open connections go on through the others. [Several domains](CONFIGURATION.md#several-domains) says when this helps, and which domains to take.

First [update](UPGRADING.md#how-to-update) both servers, because an older way out uses only the first domain. Then add one:

1. On the restricted server:

   ```sh
   sudo dnstm tunnel domain add -t my-reverse -d r.example.net
   ```

   The tunnel restarts, so open connections break. The way out connects again by itself, with the domains that it has.
2. Set the DNS records that the command prints, and check them with `dig +trace NS r.example.net`. It must show a line like `r.example.net. 300 IN NS ns.example.net.`.
3. Print the new link on the restricted server:

   ```sh
   sudo dnstm reverse share -t my-reverse
   ```

4. Join with it on each way out, here or [in the menu](#the-private-link). Do not remove anything there before: the name and the resolvers stay.

   ```sh
   sudo dnstm reverse join 'dnst://...'
   ```

To move to another domain, add the new one in this way. When each way out has joined with the new link, look there whether the new domain works. `reverse join` does not say that: for it, the tunnel works as soon as one of the domains does. So run this on each way out:

```sh
sudo dnstm reverse logs -t my-reverse
```

There must be a line like `resolver udp 8.8.8.8:53 for r.example.net works (85ms)`. If a line says that the new domain `leads to another server than the others`, its DNS records are wrong. When the new domain works on each way out, remove the old one on the restricted server:

```sh
sudo dnstm tunnel domain remove -t my-reverse -d r.example.com --force
```

Then share and join once more, so that the way out no longer asks for it.

## Several servers as the way out

Several servers can join with the same link, up to 64. One of them is in use, the first that connected. The others stand by, so that websites see only one address.

- If you stop, update or restart the one in use, another takes its place at once. If it fails, another takes its place about 5 seconds after a program next tries to connect.
- Connections that are open then break, and the programs must connect again. If the server in use has failed, they can stand still for up to 2 minutes before they break.
- When the first server returns, it stands by. DNSTM does not switch back by itself.

On the restricted server, `sudo dnstm reverse status -t my-reverse` lists the servers by number, and says which one is in use. The same command on a way out shows its own number. A server gets a new number each time its service starts.

## If it does not work

First look at the status, on both servers:

```sh
sudo dnstm reverse status -t my-reverse
```

| Status | Meaning |
| --- | --- |
| **Connected** | It works. After a failure, this can stay for up to 2 minutes, because the tunnel waits for the network to come back |
| **Not connected** | The services run, but there is no tunnel. The status on the way out says why |
| **Starting** | The service has just begun |
| **Stopped** | `sudo dnstm reverse start -t my-reverse` starts it. In single mode, only the active tunnel runs: `sudo dnstm router switch -t my-reverse` makes this one active |
| **Failing** | A service does not stay running. `sudo dnstm reverse logs -t my-reverse` says more |

**"no answer from the other server"** on the way out: check these, in this order.

1. **The restricted server:** does the status there show that its services run? In single mode, is this tunnel the active one?
2. **The link:** if the reverse tunnel was made again there, the old link no longer works. Remove the reverse tunnel on the way out, and join with the new link. If only its [domains](#several-domains) have changed, join with the new link, and remove nothing.
3. **The DNS records:** `dig +trace NS r.example.com` must show a line like `r.example.com. 300 IN NS ns.example.com.`, and `dig A ns.example.com` the address of the restricted server. A plain `dig NS r.example.com` shows nothing, even when all is right.
4. **Port 53:** it must be open for UDP in the firewall of the restricted server, and in that of its provider. Open it for TCP too. Some resolvers get large answers only over TCP: without it, open connections can break when such a resolver is the only one left.
5. **The resolvers:** try [others](#resolvers). Some drop long names: then set `max_qname_len` of the [exit](CONFIGURATION.md#exits) to 101 or less. The log names a silent resolver only while another one works.

**"the other server refuses this one: the secret is wrong"** on the way out: get the current link with `sudo dnstm reverse share -t my-reverse` on the restricted server. Remove the reverse tunnel on the way out, and join again with this link.

**"vaydns-client has ended"** on the way out: `sudo dnstm reverse logs -t my-reverse` there shows its messages.

**"not in the config"** in `sudo dnstm reverse list`: only the service of this reverse tunnel is left, for example because an older DNSTM has changed the config. `sudo dnstm reverse remove -t my-reverse --force` removes it.
