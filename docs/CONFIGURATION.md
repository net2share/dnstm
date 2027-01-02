# Configuration

All settings of DNSTM are in one JSON file, `/etc/dnstm/config.json`. For most of them you need no file: [commands and the menu](CLI.md) add tunnels and backends, change the domains of a VayDNS tunnel, switch the mode, and set the login of the proxy. This page is for everything else, and for [files](#files-on-disk), [keys](#certificates-and-keys), [ports](#ports) and the [firewall](#firewall-rules).

## Change a setting

Do not edit `/etc/dnstm/config.json` itself: many settings are also in the systemd services, so your change would have only a part of its effect, or none. Export the configuration, change the copy, and load it.

> **Warning:** `config load` replaces the whole setup, and does not ask first.
>
> - Every tunnel, backend and reverse tunnel that is not in the file is removed, and its clients can no longer connect. So make a new export each time: an old one does not have the tunnels that you have added since. If you have loaded the wrong file, load one that has the missing tunnels: their keys are still there, and the links work again.
> - All tunnels restart, and their clients are disconnected for a moment. Tunnels that you had stopped with `router stop` start again, and in single mode also an active tunnel that you had stopped with `tunnel stop`.

1. Write the configuration to a file:

   ```sh
   sudo dnstm config export -o c.json
   ```

2. Change the file, for example with `sudo nano c.json`. The tables below have all settings.

3. Check it. This also names misspelled settings, which DNSTM would ignore:

   ```sh
   sudo dnstm config validate c.json
   ```

4. Load it:

   ```sh
   sudo dnstm config load c.json
   ```

5. Delete the file, because it contains passwords: `sudo rm c.json`

If something is wrong with the file, nothing changes. If a tunnel does not stay running with the new settings, DNSTM puts the previous configuration back. If your SSH session goes through one of the tunnels, it breaks, but the loading goes on.

**Keys stay** as long as a tunnel keeps its `tag`. If you change the `tag`, leave the path of the key in the file as it is, and change the name in `route.active` and `route.default` too: then the tunnel goes on using the old key, and clients need no change.

**What you leave out gets its default,** not the value that the server has now:

| Left out | What you get |
| --- | --- |
| `route.mode` | single mode, also if the server is in multi mode |
| `route.active` | the first enabled tunnel |
| the `ssh` backend | `127.0.0.1:22`, also if your SSH server has another port |
| the `socks` backend | the one that the server has, with its login. This is the only exception |

### Several domains

A VayDNS tunnel can have up to 8 domains, and so can a [reverse tunnel](REVERSE.md#several-domains). `vaydns-client` v0.4.3 or later uses all of them at once, and so does DNSTM itself on the way out of a reverse tunnel. Older clients and apps use only one, the first in the link.

- **If one domain is blocked,** open connections go on through the others.
- **Where a resolver limits the queries for each registered domain,** several domains are faster. In our lab, with such a limit, two were about twice as fast as one, and three almost three times. Without such a limit, they are about as fast as one.
- **Take domains that are registered separately,** such as `t.example.com` and `t.example.net`. Two names below `example.com` help neither against a limit nor if all of `example.com` is blocked.
- **Take short domains, about as long as the first one.** The longest one sets how much data fits into every query, also for the others. So a long one makes uploads slower for everybody who uses the new link. In networks that let [only short names](CLI.md#short-names) through, clients cannot connect with the new link if one of its domains is too long. With the record types `cname`, `mx`, `ns` and `srv`, a long domain also leaves less room in the answers, even for people with an old link.
- **Others can see that they belong together,** because a client asks for all of them. If you want to keep a domain for later, do not add it yet.

To add one:

1. Give the tunnel the domain. If it runs, it restarts, which disconnects its clients for a moment.

   ```sh
   sudo dnstm tunnel domain add -t my-tunnel -d t.example.net
   ```

2. Set the two DNS records that the command prints. Each domain needs its own NS record. Check it with `dig +trace NS t.example.net`, which must show a line like `t.example.net. 300 IN NS ns.example.net.`.
3. Only when the records are there, [share](CLI.md#share-a-tunnel) the tunnel again. Old links go on working with the domains that they have.

Older clients and apps do not use the new domain yet, as it is not the first. `--first` makes it the first one, when you add it or later:

```sh
sudo dnstm tunnel domain add -t my-tunnel -d t.example.net --first
```

Then share the tunnel again.

In the file, the further domains are in `domains`:

```json
{
  "tag": "my-tunnel",
  "transport": "vaydns",
  "backend": "socks",
  "domain": "t.example.com",
  "domains": ["t.example.net"]
}
```

More about clients with several domains is in [Several domains](https://net2share.com/vaydns/resolvers/#several-domains) of VayDNS.

### Another domain

The key stays, but clients need the new domain.

**With VayDNS,** the old and the new domain can work side by side until everybody has the new one:

1. Add the new domain as the first one. If the tunnel runs, it restarts, which disconnects its clients for a moment.

   ```sh
   sudo dnstm tunnel domain add -t my-tunnel -d t.example.net --first
   ```

2. Set the DNS records that the command prints, and check them with `dig +trace NS t.example.net`, as in [Several domains](#several-domains).
3. Only when the records are there, [share](CLI.md#share-a-tunnel) the tunnel, and give everybody the new link. Whoever has it uses the new domain, also with older clients and apps. The old links go on working.
4. When nobody needs the old domain any more, remove it. Links that have only this domain then stop working, and with older clients and apps also links that begin with it. The new link goes on working.

   ```sh
   sudo dnstm tunnel domain remove -t my-tunnel -d t.example.com --force
   ```

**With DNSTT and Slipstream,** a tunnel has one domain. Set the [DNS records](../README.md#1-set-the-dns-records) of the new one, change the `domain` of the tunnel in the file, as in [Change a setting](#change-a-setting), and [share](CLI.md#share-a-tunnel) the tunnel again. To use both domains at the same time, add a second tunnel in multi mode. The two should be [different registered domains](CLI.md#a-registered-domain-for-each-tunnel), not two names below one. If the second tunnel should have the same key, [put a copy of the key](#your-own-key-or-certificate) into its folder first.

### Set up a server from a file

On a new server, this is a quick way to get several tunnels. The file can be short. Install DNSTM first, and then load, for example, this one, with two VayDNS tunnels in multi mode:

```json
{
  "tunnels": [
    {
      "tag": "my-tunnel",
      "transport": "vaydns",
      "backend": "socks",
      "domain": "t.example.com"
    },
    {
      "tag": "my-ssh-tunnel",
      "transport": "vaydns",
      "backend": "ssh",
      "domain": "s.example.net"
    }
  ],
  "route": { "mode": "multi" }
}
```

DNSTM makes the keys, chooses the ports, and prints the public keys.

### Back up or move a server

An export has the passwords, but **not the keys** of the tunnels. Without them, all clients need a new public key, and with a reverse tunnel, the other server has to join again. So for a backup, or to move to another server, copy the folder `/etc/dnstm/tunnels` too. [Back up and restore](CLI.md#back-up-and-restore) has the steps. If a tunnel uses [files of your own](#your-own-key-or-certificate) in another place, copy them as well.

## The file

This is the file after the installation and one `tunnel add`:

```json
{
  "listen": { "address": "0.0.0.0:53" },
  "proxy": { "port": 34512 },
  "backends": [
    {
      "tag": "ssh",
      "type": "ssh",
      "address": "127.0.0.1:22"
    },
    {
      "tag": "socks",
      "type": "socks",
      "address": "127.0.0.1:34512",
      "socks": { "user": "dnstm", "password": "GENERATED_PASSWORD" }
    }
  ],
  "tunnels": [
    {
      "tag": "my-tunnel",
      "enabled": true,
      "transport": "vaydns",
      "backend": "socks",
      "domain": "t.example.com",
      "port": 5310,
      "vaydns": {
        "mtu": 1232,
        "private_key": "/etc/dnstm/tunnels/my-tunnel/server.key"
      }
    }
  ],
  "route": { "mode": "single", "active": "my-tunnel" }
}
```

| Setting | Default | What it does |
| --- | --- | --- |
| `tunnels` | none | The list of [tunnels](#tunnels) |
| `backends` | `socks` and `ssh` | The list of [backends](#backends), which the tunnels lead to |
| `exits` | none | The reverse tunnels for which this server is the way out, see [Exits](#exits) |
| `route.mode` | `single` | `single`: only the active tunnel runs. `multi`: all enabled tunnels run. `sudo dnstm router mode` changes it without a file |
| `route.active` | first enabled tunnel | The active tunnel in single mode. `sudo dnstm router switch` changes it without a file |
| `route.default` | first enabled tunnel | In multi mode, lists mark this tunnel as the default. It has no other effect |
| `listen.address` | `0.0.0.0:53` | Where the DNS router listens in multi mode. The default means the external address of the server, see [The address of the server](#the-address-of-the-server) |
| `proxy.port` | the port of the `socks` backend | The port of the built-in SOCKS proxy. Keep both the same. If the file has no `socks` backend, the server keeps the one that it has, but with this port |

### Tags

A tag is the name of a tunnel, a backend or a reverse tunnel. Commands accept 3 to 63 characters: lowercase letters, digits and single hyphens, with a letter first. They turn uppercase letters into lowercase ones, and underscores into hyphens.

`socks`, `dnsrouter`, `router`, `default`, `all` and `none` are reserved. In the file, `socks` and `ssh` are also the tags of the two built-in backends.

A file that you load may also have uppercase letters and underscores in tags, and up to 200 characters.

## Tunnels

| Setting | Default | What it does |
| --- | --- | --- |
| `tag` | (required) | The [name](#tags) of the tunnel |
| `transport` | (required) | `vaydns`, `dnstt` or `slipstream`. We recommend `vaydns` for new tunnels |
| `backend` | (required) | The tag of the [backend](#backends) |
| `domain` | (required) | The domain whose NS record points to this server, or the first one of several. In multi mode, no other tunnel can have it, and two tunnels should not [share a registered domain](CLI.md#a-registered-domain-for-each-tunnel) |
| `domains` | none | Only VayDNS: up to 7 further domains, see [Several domains](#several-domains). None can be below another one of the tunnel, as `a.t.example.com` is below `t.example.com`. `sudo dnstm tunnel domain` changes them without a file |
| `enabled` | `true` | Whether the tunnel runs in multi mode. In single mode, `route.active` decides. The commands that start, stop or switch tunnels set it |
| `port` | the first free one from 5310 on | The port on `127.0.0.1` where the tunnel listens in multi mode: 1024 to 65535, another one for each tunnel |
| `vaydns`, `dnstt`, `slipstream` | see below | The settings of the transport |

### VayDNS

```json
{
  "tag": "my-tunnel",
  "transport": "vaydns",
  "backend": "socks",
  "domain": "t.example.com",
  "vaydns": {
    "mtu": 1232,
    "record_type": "txt"
  }
}
```

All settings are optional, and the defaults suit most servers.

| Setting | Default | What it does |
| --- | --- | --- |
| `mtu` | `1232` | The largest DNS answer in bytes, 512 to 1400. Try a smaller one if clients connect, but downloads stop, see [Payload sizes](https://net2share.com/vaydns/tuning/#payload-sizes) of VayDNS |
| `record_type` | `txt` | The DNS record type that links give to clients: `txt`, `cname`, `a`, `aaaa`, `mx`, `ns` or `srv`. With `a`, the server answers only this type, and `mtu` must be at least 730. With the others, each client can use its own type. With `cname`, `mx`, `ns` and `srv`, each domain can have at most 118 characters |
| `idle_timeout` | `10s` | A session without any packet ends after some time, which depends on this value. Clients need the same value in `-idle-timeout` |
| `keep_alive` | `2s` | How often an idle session sends a sign of life. It must be less than `idle_timeout`, and clients need the same value in `-keepalive`. With a [reverse backend](#reverse-backend), at least `500ms` |
| `private_key` | `server.key` in the [folder of the tunnel](#files-on-disk) | The file with the private key. DNSTM makes it if it is missing at the default place. A file in another place must exist |
| `log_level` | `info` | `debug`, `info`, `warning` or `error` |
| `fallback` | none | An address, such as `127.0.0.1:8888`, that gets the UDP packets that are not DNS. It works only in single mode: in multi mode, the DNS router drops these packets |
| `dnstt_compat` | `false` | [Deprecated](#deprecated-vaydns-settings). The message format of DNSTT. The record type is then always `txt`, and the defaults are `2m` for `idle_timeout` and `10s` for `keep_alive` |
| `clientid_size` | none | [Deprecated](#deprecated-vaydns-settings). The only size of client IDs, in bytes, that the server accepts. Without it, or with `2`, clients can use 2 or 4 |
| `queue_size` | `512` | [Deprecated](#deprecated-vaydns-settings). The size of the packet queue, at least 32. Below 256, fast downloads get much slower. Above 131071, set `kcp_window_size` too |
| `kcp_window_size` | half of `queue_size` | [Deprecated](#deprecated-vaydns-settings). The [KCP window](#kcp-window) in packets, at most `queue_size`, and at most 65535 |
| `queue_overflow` | `drop` | [Deprecated](#deprecated-vaydns-settings). What happens when the queue is full: `drop` loses packets, `block` makes the sender wait |

#### KCP window

`kcp_window_size` limits how many packets of a download can wait at the server in front of new data. **Keep the default,** which is 256.

If you have set 64 or 128 because websites loaded slowly beside a download, remove it: it no longer helps if there are few queries per second. On a fast path, 64 halves the speed of downloads, and 128 makes them 9 to 16 % slower. See [Websites load slowly beside a download](https://net2share.com/vaydns/tuning/#websites-load-slowly-beside-a-download) of VayDNS.

`kcp_window_size` is [deprecated](#deprecated-vaydns-settings), so remove it. Also remove a `queue_size` other than 512, because without `kcp_window_size`, the window is half of it. Clients need no change.

#### Deprecated VayDNS settings

These still work, but `tunnel add`, `config load` and `config validate` warn about them. For the last three, `dnstm update` does so too when it installs a new `vaydns-server`. Change them as in [Change a setting](#change-a-setting).

**`dnstt_compat`** goes away with VayDNS 0.5. What to do depends on the clients:

- **Some use `dnstt-client`:** change the `transport` of the tunnel to `dnstt`, rename its `vaydns` part to `dnstt`, and keep only `mtu` and `private_key` in it. The tunnel keeps its key. The clients need no change, also not `vaydns-client` with `-dnstt-compat`.
- **All use `vaydns-client`:** remove `dnstt_compat`, and also `idle_timeout` and `keep_alive`, which have the values for DNSTT. At the same time, leave out `-dnstt-compat`, `-idle-timeout` and `-keepalive` at the clients. With `-max-qname-len 253`, their uploads stay as fast as before. If the domain has more than 54 characters, they need it to connect.

**`clientid_size`** goes away with VayDNS 0.5.

- **If it is 4,** as in tunnels that DNSTM v0.8.1 or v0.8.2 made, you can remove it. The clients keep working, and those with 2 bytes can connect too. This needs `vaydns-server` v0.3.0 or later, which `sudo dnstm update --force` installs. Keep the 4 if hundreds of people use the tunnel, some with a `vaydns-client` before v0.3.0, see [Servers with many users](https://net2share.com/vaydns/upgrading/#servers-with-many-users) of VayDNS.
- **Another size:** keep it as long as clients set it.

**`queue_size`, `kcp_window_size` and `queue_overflow`** go away with VayDNS 0.5. Remove them: the defaults are best, and clients need no change. DNSTM itself writes the size 512 into the config. It is the default, and you can leave it.

The log of a tunnel can also call the option `-record-type` deprecated. You need not do anything about that.

### DNSTT

```json
{
  "tag": "my-tunnel",
  "transport": "dnstt",
  "backend": "socks",
  "domain": "t.example.com",
  "dnstt": {
    "mtu": 1232
  }
}
```

| Setting | Default | What it does |
| --- | --- | --- |
| `mtu` | `1232` | The largest DNS answer in bytes, 512 to 1400 |
| `private_key` | `server.key` in the [folder of the tunnel](#files-on-disk) | The file with the private key. DNSTM makes it if it is missing at the default place. A file in another place must exist |

The domain can have at most 101 characters: with a longer one, `dnstt-client` does not start.

### Slipstream

```json
{
  "tag": "my-tunnel",
  "transport": "slipstream",
  "backend": "socks",
  "domain": "t.example.com"
}
```

| Setting | Default | What it does |
| --- | --- | --- |
| `slipstream.cert` | `cert.pem` in the [folder of the tunnel](#files-on-disk) | The file with the certificate |
| `slipstream.key` | `key.pem` in the same folder | The file with its private key |

Set both or none. DNSTM makes the files if they are missing at the default place. Files in another place must exist.

The domain can have at most 33 characters: with a longer one, `slipstream-client` starts, but no data gets through.

## Backends

A backend is what a tunnel leads to.

| `type` | Where the traffic goes | Transports |
| --- | --- | --- |
| `socks` | To the [built-in SOCKS5 proxy](#socks5-backend) | all |
| `ssh` | To the [SSH server](#ssh-backend) of this machine | all |
| `custom` | To [any other TCP address](#custom-backend) | all |
| `shadowsocks` | To a [Shadowsocks server](#shadowsocks-backend), which DNSTM runs | Slipstream |
| `reverse` | Out through another server, see [Reverse backend](#reverse-backend) | VayDNS |

| Setting | What it does |
| --- | --- |
| `tag` | Required. The [name](#tags) of the backend |
| `type` | Required. One of the types above |
| `address` | Required, except for `shadowsocks`, which has none. An IP address or a name, and a port |
| `socks`, `shadowsocks`, `reverse` | The settings of this type |

The backends with the tags `socks` and `ssh` are built in, and always there. One of type `socks` or `ssh` with another tag is a server of your own. For a proxy of your own, DNSTM only writes the login into links.

### SOCKS5 backend

```json
{
  "tag": "socks",
  "type": "socks",
  "address": "127.0.0.1:34512",
  "socks": {
    "user": "dnstm",
    "password": "GENERATED_PASSWORD"
  }
}
```

The built-in proxy is part of DNSTM, and runs as the service `dnstm-socks`. The installation chooses a free port from 10000 to 59999, and makes the password.

- **Address:** it must be on `127.0.0.1`.
- **Login:** user and password have at most 255 bytes each. You can change them without a file, and clients then need the new ones. This command asks for the password:

  ```sh
  sudo dnstm backend auth -t socks --user USER --password-stdin
  ```

- **Without a login** (no `socks` part, or `backend auth -t socks --disable`), everybody who can use a tunnel to the proxy gets to the internet through your server. With a Slipstream tunnel, knowing its domain is enough for that.
- **Limits:** it carries only TCP. It refuses addresses on the server itself, in private networks and in other special ranges, such as the metadata service of a cloud. A connection without any data for 10 minutes is closed. At the same time, it takes one connection for each 256 KiB of the server's memory, but at least 512 and at most 8,192.

### SSH backend

```json
{
  "tag": "ssh",
  "type": "ssh",
  "address": "127.0.0.1:22"
}
```

DNSTM does not look for the port of your SSH server. If it is not 22, change `address` here.

Create users for the tunnel with `sudo dnstm ssh-users`, see [SSH Tunnel Users](CLI.md#ssh-tunnel-users). Unlike users of the SOCKS proxy, they can connect to everything that the server can reach, also to services on its `127.0.0.1` and in its private network.

If root can log in to this server with a password, an SSH key is safer. Once the key works, set `PermitRootLogin` to `prohibit-password`, and reload sshd. Look in `/etc/ssh/sshd_config.d` too, because the files there count first.

### Shadowsocks backend

```json
{
  "tag": "my-shadowsocks",
  "type": "shadowsocks",
  "shadowsocks": {
    "password": "YOUR_PASSWORD",
    "method": "aes-256-gcm",
    "block_private": true
  }
}
```

| Setting | Default | What it does |
| --- | --- | --- |
| `password` | (required) | The password. `backend add` makes one if you give none |
| `method` | `aes-256-gcm` | The encryption: `aes-256-gcm`, `aes-128-gcm` or `chacha20-ietf-poly1305` |
| `block_private` | `false`, but `backend add` sets `true` | Whether clients are kept away from the server itself and from private networks |

**Set `block_private` to `true`.** Without it, clients can reach services on the server that listen only on `127.0.0.1`. To turn it on for an existing backend, see [Change a setting](#change-a-setting). Clients need no change.

With `block_private`, the tunnels go out through the built-in SOCKS proxy. So its limits are true for them too, and they run only while it runs:

- `sudo dnstm backend status -t my-shadowsocks` says whether the proxy runs.
- If another program has the port of the proxy, the tunnel does not start. Stop that program, and start the tunnel again.
- If you stop `dnstm-socks` yourself, the tunnel stops too. `sudo dnstm router start` starts both again.

**If a client cannot connect:** DNSTM keeps the sites that clients visit out of the log of `ssserver`, and with them the messages about wrong passwords. To see these messages for a while, run `sudo systemctl edit dnstm-my-tunnel`, with the tag of the tunnel after `dnstm-`, and add:

```ini
[Service]
Environment=RUST_LOG=info
```

Then restart the tunnel. Afterwards, `sudo systemctl revert dnstm-my-tunnel` and another restart turn it off again. This removes all changes that you have made with `systemctl edit` there.

### Custom backend

```json
{
  "tag": "my-proxy",
  "type": "custom",
  "address": "127.0.0.1:8000"
}
```

`address` is any TCP address that the server can reach.

### Reverse backend

The way out of a [reverse tunnel](REVERSE.md), on the restricted server. `sudo dnstm reverse add` makes it, together with its tunnel.

```json
{
  "tag": "my-tunnel",
  "type": "reverse",
  "address": "127.0.0.1:41873",
  "reverse": {
    "secret": "64_HEX_DIGITS",
    "proxy": "127.0.0.1:1080",
    "user": "GENERATED_USER",
    "password": "GENERATED_PASSWORD"
  }
}
```

| Setting | What it does |
| --- | --- |
| `address` | Where the tunnel delivers the connections that the other server has opened. It must be on `127.0.0.1` |
| `reverse.secret` | What the other server must know to be the way out: 64 hex digits. It is part of the link, so if you change it, the other server has to join again |
| `reverse.proxy` | The address of the SOCKS5 proxy for the programs on this server. It must be on `127.0.0.1` |
| `reverse.user`, `reverse.password` | The login of this proxy, at most 255 bytes each. Without both, everybody who can connect to `127.0.0.1` on this server, such as SSH tunnel users, gets out through the other server |

Each reverse backend has exactly one tunnel. That tunnel uses VayDNS, without `dnstt_compat` and `clientid_size`.

## Exits

`exits` has the reverse tunnels for which this server is the way out. `sudo dnstm reverse join` adds them.

```json
{
  "exits": [
    {
      "tag": "my-tunnel",
      "domain": "r.example.com",
      "pubkey": "64_HEX_DIGITS",
      "secret": "64_HEX_DIGITS",
      "resolvers": ["8.8.8.8", "tls://1.1.1.1"]
    }
  ]
}
```

| Setting | Default | What it does |
| --- | --- | --- |
| `tag` | (required) | The [name](#tags). It must differ from those of the reverse tunnels that this server has itself |
| `domain` | (required) | The domain of the tunnel |
| `domains` | none | Up to 7 further domains, as in the tunnel. `reverse join` with a new link changes them, see [Several domains](REVERSE.md#several-domains) |
| `pubkey` | (required) | The public key of the tunnel |
| `secret` | (required) | `reverse.secret` of the other server |
| `enabled` | `true` | Whether it runs, in both modes. `reverse start` and `reverse stop` set it |
| `resolvers` | `8.8.8.8` and `1.1.1.1` | The DNS resolvers, which are used together: an address with or without a port (UDP), or one that begins with `tcp://`, `tls://` or `https://`. See [Resolvers](REVERSE.md#resolvers) |
| `max_qname_len` | `253` | The longest DNS name to send, 60 to 253. Longer names carry more data, but some resolvers drop them. Then set `101` or less |
| `record_type` | `txt` | The DNS record type, as in the tunnel |
| `idle_timeout` | `10s` | As in the tunnel |
| `keep_alive` | `2s` | As in the tunnel. At least `500ms`, and less than `idle_timeout` |

## The address of the server

By default, DNSTM answers on one address, the **external address** of the server: the first public IPv4 address in the list of `ip addr`. The A record of your domain must point to the address under which the server can be reached from the internet. On most servers, that is the same one.

- **Several public addresses:** to use another one than the first, use multi mode, and set `listen.address`, for example to `203.0.113.7:53`. Single mode always uses the first one.
- **The address has changed:** run `sudo dnstm router restart`.
- **The address comes late,** as after a boot with a slow network: in multi mode, the DNS router may first listen on another address, such as that of Docker's bridge. It looks again every 5 seconds, and moves when the server has its own.
- **No public address on the server,** as at cloud providers that translate addresses (NAT): DNSTM takes the first private one. The A record needs the public address that your provider shows. If a server also has an address from `100.64.0.0/10`, as with Tailscale, it takes the one of the network card with the default route.
- **IPv6:** use multi mode, and set `listen.address` to `[::]:53`. Then the DNS router listens on all addresses, IPv4 too, and you can add an AAAA record next to the A record.
  - This fails while another program, such as systemd-resolved, has port 53 on any address. Then give one address, such as `[2001:db8::1]:53`. The server answers only there.
  - Use `[::]:53` only on a server with one IPv4 and one IPv6 address. With more, answers can leave from another address than the one that was asked, and resolvers drop them.

## Files on disk

| Path | What it is |
| --- | --- |
| `/etc/dnstm/config.json` | The configuration. Only root and the services of DNSTM that need it can read it, because it contains passwords |
| `/etc/dnstm/tunnels/TAG/` | The folder of a tunnel, with its key. `tunnel remove` deletes it, `config load` does not |
| in this folder: `server.key`, `server.pub` | VayDNS and DNSTT: the private and the public key |
| in this folder: `cert.pem`, `key.pem` | Slipstream: the certificate and its private key |
| in this folder: `config.json` | Slipstream with Shadowsocks: the settings for `ssserver`. DNSTM writes this file |
| `/etc/dnstm/versions.json` | The versions of the installed programs |
| `/usr/local/bin/.dnstm-update/` | Only during an update: the new programs, and the old ones |
| `/etc/dnstm/upgrade.json` | How many [upgrade steps](ARCHITECTURE.md#upgrades) have run |
| `/etc/dnstm/upgrade-renames.json` | Only while an upgrade renames tunnels |
| `/etc/dnstm/firewalld-ports` | The ports that DNSTM has opened in firewalld, if any |
| `/etc/systemd/system/dnstm-*.service` | The [services](ARCHITECTURE.md#services). DNSTM writes them again when settings change. For changes of your own, use `systemctl edit`, which DNSTM leaves alone |

The services run as the user `dnstm`, which has no login shell and no home folder. It owns the folders of the tunnels, and nobody else but root can open them.

These programs are in `/usr/local/bin`. To copy them, use `sudo`:

| Program | What it is |
| --- | --- |
| `dnstm` | DNSTM itself, also the DNS router and the SOCKS proxy |
| `vaydns-server`, `dnstt-server`, `slipstream-server` | The servers of the transports |
| `ssserver` | The Shadowsocks server |
| `vaydns-client` | Only on a server that is the way out of a reverse tunnel |
| `sshtun-user` | Manages the users for SSH tunnels |

On 386 and armv7, `dnstt-server`, `slipstream-server` and `ssserver` do not exist, see [Requirements](../README.md#requirements).

## Certificates and keys

DNSTM makes them for each tunnel, when you add it or load it from a file. It never replaces an existing private key.

| Transport | What DNSTM makes | What clients need |
| --- | --- | --- |
| VayDNS, DNSTT | A Curve25519 key pair, as 64 hex digits each | The public key |
| Slipstream | A self-signed certificate (ECDSA P-256), valid for 10 years | The certificate, to check that it is your server |

This shows the public key, or the SHA-256 fingerprint of the certificate:

```sh
sudo dnstm tunnel status -t my-tunnel
```

To get a new key, remove the tunnel with `tunnel remove`, and add it again. All clients then need the new one.

### Your own key or certificate

Put it into a folder with the name of the tunnel, and then add the tunnel with the same name (`-t my-tunnel`). DNSTM then uses it. For VayDNS and DNSTT, the file is `server.key`:

```sh
sudo mkdir -p /etc/dnstm/tunnels/my-tunnel
sudo cp YOUR_KEY_FILE /etc/dnstm/tunnels/my-tunnel/server.key
```

For Slipstream, it is `cert.pem` and `key.pem`. The two must belong together, and the key must have no password.

Files can also stay in another place, such as `/etc/ssl/dnstm`. Then write their paths into `private_key`, or into `cert` and `key`, and [load the configuration](#change-a-setting). DNSTM never changes them. For such files:

- The user `dnstm` must be able to read them.
- They cannot be in `/home`, `/root`, `/run/user`, `/tmp` or `/var/tmp`, which the services do not see.
- The path begins with `/`, and has no spaces, quotes or backslashes.
- Keep them outside `/etc/dnstm/tunnels`, because DNSTM deletes folders there.
- A good place is a folder of your own in `/etc/dnstm`, such as `/etc/dnstm/keys`. Other tunnels do not see the files there. `dnstm uninstall` deletes it, so keep a copy. If the path is a link and you let it point to another file, load the configuration again.

## Ports

| Port | Where | What listens there |
| --- | --- | --- |
| 53, UDP and TCP | the [address of the server](#the-address-of-the-server) | Single mode: the active tunnel (DNSTT and Slipstream only on UDP). Multi mode: the DNS router |
| from 5310 on | `127.0.0.1` | Multi mode: the tunnels |
| one from 10000 to 59999 | `127.0.0.1` | The SOCKS proxy. `sudo dnstm backend status -t socks` shows the port |
| 1080, or the next free one | `127.0.0.1` | The proxy of a reverse tunnel, for programs on this server |

Only port 53 has to be reachable from the internet.

- **Another program has port 53:** `sudo ss -lntup 'sport = :53'` shows which one. A resolver on `127.0.0.53`, such as systemd-resolved, can stay. A DNS server that listens on all addresses, such as BIND or dnsmasq, cannot: turn it off, or let it listen only on `127.0.0.1`. Then run `sudo dnstm router start`.
- **Another port than 53:** resolvers always ask on port 53. Another port in `listen.address` helps only if something in front of the server forwards port 53 to it.
- **A server behind a router of your own:** forward port 53 to it there, for UDP and TCP.

## Firewall rules

DNSTM opens port 53 for UDP and TCP in ufw, firewalld or iptables. It does so when you install it, start the router or switch the mode. In these places, you also have to open port 53 yourself:

- in the firewall of your hosting provider, if it has one
- if you use another firewall on the server, such as nftables rules of your own

If you filter traffic on the loopback interface, let all of `127.0.0.0/8` reach the ports of VayDNS tunnels, over UDP and TCP.

DNSTM adds only the rules below, no NAT rules, and it does not reload the firewall. If a rule already opens the port for everybody, it stays as it is. DNSTM warns about a `limit` rule of ufw, because it slows tunnels down. `dnstm uninstall` removes the rules that DNSTM has added, and prints the commands that remove others which open port 53.

**ufw.** If ufw is installed but off, it gets these rules too, so that port 53 stays open when you turn it on:

```sh
sudo ufw allow 53/udp comment dnstm
sudo ufw allow 53/tcp comment dnstm
```

**firewalld.** The rules have no comments there, so DNSTM writes the ports that it has opened into `/etc/dnstm/firewalld-ports`:

```sh
sudo firewall-cmd --add-port=53/udp --add-port=53/tcp
sudo firewall-cmd --permanent --add-port=53/udp --add-port=53/tcp
```

**iptables,** if neither of the two is active. With IPv6 on the server, `ip6tables` gets the same rules:

```sh
sudo iptables -I INPUT -p udp --dport 53 -m comment --comment dnstm -j ACCEPT
sudo iptables -I INPUT -p tcp --dport 53 -m comment --comment dnstm -j ACCEPT
```

They are saved only on servers that already save their rules, with `netfilter-persistent` or in `/etc/sysconfig/iptables`. `netfilter-persistent` saves all rules that are active at that moment, also those of other programs, such as Docker and fail2ban.
