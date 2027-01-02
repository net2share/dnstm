# DNSTM

[فارسی](docs/fa/README.md)

DNSTM (DNS Tunnel Manager) sets up and runs DNS tunnel servers on Linux. A DNS tunnel carries connections inside DNS messages, for networks where little else gets through.

DNSTM does everything on the server: it installs the tunnel programs, makes the keys, sets up a proxy, the firewall rules and the systemd services. It also updates all of this with one command. You use it with a menu or with commands.

## Quick start

This sets up a [VayDNS](https://github.com/net2share/vaydns#readme) tunnel with a SOCKS5 proxy, which we recommend for new tunnels. You need a Linux server with root access and a free port 53, and a domain. See [Requirements](#requirements) for the details.

### 1. Set the DNS records

At the provider of your domain, add these two records, with the address of your server instead of `203.0.113.2`:

| Type | Name | Value |
| --- | --- | --- |
| A | `ns.example.com` | `203.0.113.2` |
| NS | `t.example.com` | `ns.example.com` |

`t.example.com` is then the domain of the tunnel. Choose a short, neutral name like `t`: some networks block names that hint at a tunnel or a VPN, and others let [only short names](https://net2share.com/dnstm/commands/#short-names) through. If your provider offers to proxy the A record, as Cloudflare does, turn that off for `ns`. Add no AAAA record for `ns`, because DNSTM answers over IPv4 only, unless you change that. More about these records is in [DNS zone](https://net2share.com/vaydns/dns-setup/#dns-zone) of VayDNS.

If your hosting provider has a firewall of its own, open port 53 there for UDP and TCP.

### 2. Install DNSTM on the server

It asks once whether to go on. Answer with `y`.

```sh
curl -sSL https://raw.githubusercontent.com/net2share/dnstm/main/install.sh | sudo bash
```

If a download fails, run the command again. If it then says that DNSTM is already installed, run `sudo dnstm install`, which finishes the installation. A server that cannot reach GitHub can [get the programs from another one](https://net2share.com/dnstm/reverse/#2-install-dnstm-on-both-servers).

### 3. Add a tunnel

`my-tunnel` is a name of your choice.

```sh
sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend socks --domain t.example.com
```

Or run `sudo dnstm` and choose Tunnels → Add in the menu.

### 4. Get the link for clients

```sh
sudo dnstm tunnel share -t my-tunnel --readable
```

The link has everything that a client needs: the public key after `pubkey=`, and the user and password of the proxy after `user=` and `password=`. Each value ends before the next `&`, and the password before the `#`.

**Keep the link private.** Everybody who has it can use the tunnel.

### 5. Connect from your computer

Download `vaydns-client` for your system from the [releases page of VayDNS](https://github.com/net2share/vaydns/releases), for example `vaydns-client-linux-amd64`. Rename the file to `vaydns-client`, and make it executable with `chmod +x vaydns-client`. For Windows, see [Client setup](https://net2share.com/dnstm/client/#2-download-the-client). Start it with the public key from the link, and leave the terminal open:

```sh
./vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain t.example.com -listen 127.0.0.1:7000
```

Test it in a second terminal, with the user and password from the link:

```sh
curl --proxy socks5h://USER:PASSWORD@127.0.0.1:7000/ https://wtfismyip.com/text
```

It prints the address of your server.

**For a browser,** the tunnel needs the SSH backend, because browsers cannot log in to this proxy: see [A tunnel for browsers](https://net2share.com/dnstm/client/#a-tunnel-for-browsers). [Client setup](https://net2share.com/dnstm/client/) also has other tunnels, other resolvers, and what to do if it does not work.

## What DNSTM can run

A tunnel is a **transport**, a **backend** and a domain. The transport carries the data inside DNS. The backend is what the tunnel leads to.

| Transport | What it is |
| --- | --- |
| **VayDNS** | Our own DNS tunnel. Recommended for new tunnels. A tunnel can have [several domains](https://net2share.com/dnstm/configuration/#several-domains), in case one is blocked |
| **DNSTT** | The classic DNS tunnel |
| **Slipstream** | A DNS tunnel with TLS encryption. Clients can only use plain DNS |

| Backend | What it is | Transports |
| --- | --- | --- |
| **SOCKS** | The built-in SOCKS5 proxy, with a generated password. It refuses addresses on the server and in private networks | all |
| **SSH** | The SSH server of this machine, for [users who can only open tunnels](https://net2share.com/dnstm/commands/#ssh-tunnel-users). Best for browsers | all |
| **Shadowsocks** | An encrypted proxy | Slipstream |
| **Custom** | Any other TCP address, for example a proxy of your own | all |

## One tunnel or several

In **single mode**, the default, one tunnel is active, and it listens on port 53 itself:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/single-mode-dark.svg">
  <img src="docs/images/single-mode-light.svg" alt="Single mode: DNS resolvers send the queries to port 53 of your server, where the active tunnel listens. It hands the traffic to its backend, which connects to the internet.">
</picture>

In **multi mode**, several tunnels run at once, each with its own domain or domains. A DNS router listens on port 53 and passes each query on to the right tunnel:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/multi-mode-dark.svg">
  <img src="docs/images/multi-mode-light.svg" alt="Multi mode: DNS resolvers send the queries to port 53 of your server, where the DNS router listens. It passes each query on to the tunnel of that domain. The tunnels listen on 127.0.0.1, from port 5310 on, and hand the traffic to their backends, which connect to the internet.">
</picture>

```sh
sudo dnstm router mode multi          # Run all tunnels at once
sudo dnstm router mode single         # Back to one
sudo dnstm router switch -t TUNNEL    # Single mode: choose the active tunnel
```

**In multi mode, no two tunnels should share a registered domain:** take `t.example.com` and `t.example.net`, not two names below `example.com`. Otherwise, a large DNS resolver can stop answering for all of them when they are busy, see [Single mode and multi mode](https://net2share.com/dnstm/commands/#single-mode-and-multi-mode).

## A server on a restricted network

Such a server can use the free internet of another server in two ways:

- **Direct tunnel,** for most cases: set up DNSTM on the server with free internet access, and run the client on the restricted one. Downloads are fast, uploads slow.
- **[Reverse tunnel](https://net2share.com/dnstm/reverse/),** for fast uploads. It might also help if the restricted server cannot reach any DNS resolver itself, because it only has to answer queries.

## Everyday commands

```sh
sudo dnstm                                # The menu
sudo dnstm router status                  # What runs, and what does not
sudo dnstm tunnel list                    # All tunnels
sudo dnstm tunnel status -t my-tunnel     # Domain, public key and settings of a tunnel
sudo dnstm tunnel logs -t my-tunnel       # Its log
sudo dnstm tunnel remove -t my-tunnel --force
sudo dnstm update                         # Is there something new?
sudo dnstm update --force                 # Install it
sudo dnstm uninstall --force              # Remove all tunnels, keys and services. SSH Tunnel Users stay
```

## Documentation

The website has the docs of the latest release. Those of this branch are in [docs/](docs).

| Page | What is in it |
| --- | --- |
| [Client setup](https://net2share.com/dnstm/client/) | Connect from your computer, with each kind of tunnel, and use it in a browser |
| [Commands](https://net2share.com/dnstm/commands/) | All commands and flags, and the menu |
| [Configuration](https://net2share.com/dnstm/configuration/) | Change settings, the configuration file, certificates and keys, ports, firewall |
| [Reverse tunnels](https://net2share.com/dnstm/reverse/) | Fast uploads from a server on a restricted network |
| [Upgrading](https://net2share.com/dnstm/upgrading/) | What to do when you update |

For developers: [Architecture](https://net2share.com/dnstm/architecture/), [Development](https://net2share.com/dnstm/development/), [Testing](https://net2share.com/dnstm/testing/).

## Requirements

- Linux with systemd: Debian, Ubuntu, RHEL, CentOS or Fedora
- Root access
- amd64 or arm64. On 386 and armv7 (with VFPv3), only VayDNS is offered, because there are no server programs for the others
- For Slipstream: glibc 2.28 or later, as in Debian 10, Ubuntu 20.04 and RHEL 8
- A domain of which you can change the DNS records
- Port 53 free on the server, for UDP and TCP. [Ports](https://net2share.com/dnstm/configuration/#ports) says what to do if another program has it
- For tunnels with the SSH backend: OpenSSH 8.2 or later

## Build from source

You need Go 1.26 or later.

```sh
git clone https://github.com/net2share/dnstm.git
cd dnstm
go build -o dnstm .
sudo ./dnstm install
```

## License

[MIT](LICENSE). The licenses of the libraries in the program come with each release, in `THIRD-PARTY.txt`.
