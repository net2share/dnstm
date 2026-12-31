# Client Setup

**VayDNS tunnels:** use `vaydns-client`, see [VayDNS SOCKS](#vaydns-socks) and [VayDNS SSH](#vaydns-ssh). It does not read `dnst://` URLs: [this table](https://github.com/net2share/vaydns/blob/main/docs/getting-started.md#if-you-have-a-dnst-link) says which part of the readable form belongs to which flag.

**DNSTT and Slipstream tunnels:** use dnstc as below, or their own clients.

**Browsing:** Chrome and Firefox cannot log in to a SOCKS5 proxy, and the built-in proxy has a login, so `curl` works with a SOCKS backend but the browser does not. Use a tunnel with the SSH backend instead: `ssh -D` gives the browser a proxy without a login. Or turn the login off with `sudo dnstm backend auth -t socks --disable`. That is less safe: everyone who can use a tunnel to this proxy then gets to the internet through your server. With Slipstream, knowing the domain is enough.

**Privacy:** with plain DNS (`-udp`, `-tcp`, and always with Slipstream), your network can see the domain of the tunnel. `-doh` and `-dot` hide it, but not the amount of traffic.

## Quick Setup with dnstc

With [dnstc](https://github.com/net2share/dnstc) (DNS Tunnel Client), generate a shareable URL on the server and import it on the client.

dnstc supports Slipstream and DNSTT tunnels with SOCKS, SSH and Shadowsocks backends (Shadowsocks with Slipstream only). For VayDNS tunnels and custom backends, use the manual setup below. URLs from dnstm v0.8.0 and later need a current dnstc: `go install github.com/net2share/dnstc@latest`.

```bash
# On the server — generate a shareable URL
sudo dnstm tunnel share -t my-tunnel

# For SSH backend tunnels, include credentials
sudo dnstm tunnel share -t my-tunnel --user tunnel-user --password secret
```

This outputs a `dnst://` URL containing all connection info (transport, domain, certificates/keys, backend credentials), in the base64-JSON form of the [dnst:// URL specification](https://github.com/net2share/dnst-url-spec); `--readable` gives the human-readable form.

**Keep the URL private.** Anyone who has it can use the tunnel, and it contains the password or key. The base64 form is no protection, everybody can decode it. For SSH, share a [tunnel user](CLI.md#ssh-users), never your own account.

A link from `dnstm reverse add`, for a [reverse tunnel](REVERSE.md), looks similar (`dnst://<domain>/vaydns/reverse?...` in the readable form), but is not for clients: it is for the server that becomes the way out, and private like a password.

```bash
# On the client — download the client binaries, then import the URL (quote it for the shell)
dnstc install
dnstc tunnel import 'dnst://...'

# Linux with systemd: install the service once, then start it
sudo dnstc daemon enable
dnstc daemon start
```

Without systemd (macOS, some Linux systems), run `dnstc daemon run` instead of the last two commands and keep that terminal open: it starts the tunnels. In a second terminal, `dnstc daemon status` shows the proxy address (usually `127.0.0.1:1080`), and `dnstc` opens the menu. If you add another tunnel later, run `dnstc daemon start` there.

- **macOS**: dnstc runs only DNSTT tunnels. `dnstc install` shows an error for `slipstream-client`: ignore it.
- **Windows**: dnstc can't download its tunnel programs. Use the [manual setup](#manual-setup) for DNSTT and VayDNS tunnels. Slipstream has no Windows version there.

See the [dnstc README](https://github.com/net2share/dnstc#readme) for installing dnstc.

## Manual Setup

For manual client setup without dnstc, follow the sections below.

### Prerequisites

Download client binaries:

- [slipstream-client](https://github.com/net2share/slipstream-rust-build/releases)
- [dnstt-client](https://github.com/net2share/dnstt/releases) (builds of [dnstt](https://www.bamsoftware.com/software/dnstt/))
- [vaydns-client](https://github.com/net2share/vaydns/releases)
- [sslocal](https://github.com/shadowsocks/shadowsocks-rust/releases) (for Shadowsocks)

### Connection Info

Get connection details from the server:

```bash
sudo dnstm tunnel status -t <tag>
```

This shows:

- Domain
- Certificate fingerprint (Slipstream)
- Public key (DNSTT, VayDNS)
- User (SOCKS backend; generated at install). The password is hidden here: `sudo dnstm backend status -t socks` shows it, and `dnstm tunnel share` puts it in the URL.

## Certificate/Key Files

Certificate and key files are stored per-tunnel on the server:

- Slipstream certificates: `/etc/dnstm/tunnels/<tag>/cert.pem`
- DNSTT public keys: `/etc/dnstm/tunnels/<tag>/server.pub`
- VayDNS public keys: `/etc/dnstm/tunnels/<tag>/server.pub`

## Slipstream + Shadowsocks

### 1. Get Connection Info

```bash
# On server
sudo dnstm tunnel status -t <tag>        # domain
sudo dnstm backend status -t <backend>   # Shadowsocks password and method
```

Note the domain, password, and encryption method. `dnstm tunnel share -t <tag>` also gives all of them in one client config URL.

### 2. Copy Certificate

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/cert.pem ./cert.pem
```

### 3. Start Tunnel and Connect

```bash
# Start slipstream tunnel (creates local TCP port)
slipstream-client -d DOMAIN -r 8.8.8.8:53 --cert cert.pem -l 5201 &

# Connect sslocal through the tunnel
sslocal -s 127.0.0.1:5201 -k "PASSWORD" -m METHOD -b 127.0.0.1:1080
```

### 4. Test

```bash
curl -x socks5h://127.0.0.1:1080 https://httpbin.org/ip
```

## Slipstream SOCKS

### 1. Copy Certificate

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/cert.pem ./cert.pem
```

### 2. Connect

```bash
slipstream-client -d DOMAIN -r 8.8.8.8:53 --cert cert.pem -l 1080
```

The tunnel acts directly as a SOCKS5 proxy: it reaches dnstm's SOCKS proxy on the server, which asks for the backend's user and password.

### 3. Test

```bash
curl -x socks5h://USER:PASSWORD@127.0.0.1:1080 https://httpbin.org/ip
```

## Slipstream SSH

### 1. Copy Certificate

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/cert.pem ./cert.pem
```

### 2. Start Tunnel

```bash
slipstream-client -d DOMAIN -r 8.8.8.8:53 --cert cert.pem -l 2222
```

### 3. SOCKS Proxy via SSH

```bash
ssh -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1
```

It prints nothing and keeps running. [Tunnel users](CLI.md#ssh-users) have no shell, so without `-N` it ends at once.

Then use `127.0.0.1:1080` as SOCKS5 proxy.

### 4. Test with curl

```bash
# Start SSH with dynamic port forwarding in background, unless step 3 is still running
ssh -f -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1

# Test connection
curl -x socks5h://127.0.0.1:1080 https://httpbin.org/ip
```

## DNSTT SOCKS

### 1. Get Public Key

From server:

```bash
sudo dnstm tunnel status -t <tag>
```

Copy the public key (64 hex digits).

### 2. Connect

```bash
dnstt-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY DOMAIN 127.0.0.1:1080
```

Or with key file:

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/server.pub ./
dnstt-client -udp 8.8.8.8:53 -pubkey-file server.pub DOMAIN 127.0.0.1:1080
```

### 3. Test

```bash
curl -x socks5h://USER:PASSWORD@127.0.0.1:1080 https://httpbin.org/ip
```

## DNSTT SSH

### 1. Get Public Key

```bash
sudo dnstm tunnel status -t <tag>
```

### 2. Start Tunnel

```bash
dnstt-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY DOMAIN 127.0.0.1:2222
```

### 3. SOCKS Proxy via SSH

```bash
ssh -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1
```

It prints nothing and keeps running. [Tunnel users](CLI.md#ssh-users) have no shell, so without `-N` it ends at once.

### 4. Test with curl

```bash
# Start SSH with dynamic port forwarding in background, unless step 3 is still running
ssh -f -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1

# Test connection
curl -x socks5h://127.0.0.1:1080 https://httpbin.org/ip
```

## VayDNS Settings

`vaydns-client` must use the same settings as the server. Pass a flag only if its value differs from the default:

| `tunnel add` flag | `vaydns-client` flag | Default                              |
| ----------------- | -------------------- | ------------------------------------ |
| `--record-type`   | `-record-type`       | none (see below)                     |
| `--clientid-size` | `-clientid-size`     | `2` or `4` (see below)               |
| `--idle-timeout`  | `-idle-timeout`      | `10s` (`2m` with `-dnstt-compat`)    |
| `--keepalive`     | `-keepalive`         | `2s` (`10s` with `-dnstt-compat`)    |
| `--dnstt-compat`  | `-dnstt-compat`      | off                                  |

`dnstm tunnel status -t <tag>` shows the client ID size:

- **2 or 4 bytes** (the default): clients need no `-clientid-size`.
- **Another size**, such as 4 for the tunnels that v0.8.1 and v0.8.2 added: add `-clientid-size` with that size to the commands below. Only `vaydns-client` v0.3.0 and later finds out by itself that it is 4.

If `tunnel status` shows the record type `automatic`, clients need no `-record-type`. Without a record type, or with `txt`, links name none, except in dnstt-compat mode, which knows only TXT. `vaydns-client` then starts with TXT, and from v0.4.1 on, it looks for another type if TXT does not work. With `-record-type`, also with `-record-type txt`, it uses only that one.

With the record types `a` and `aaaa`, clients need `vaydns-client` v0.3.0 or later.

A client can use another record type than its tunnel, for example if a network blocks one. For clients with `a`, the tunnel's MTU must be at least 730. The server answers only the type of the tunnel if that is `a`, in dnstt-compat mode, and for tunnels with another type than `txt` from before v0.9.0, until the next `config load`, `router switch` or change of the mode.

`dnstm tunnel share -t <tag> --readable` prints a tunnel's values as URL parameters. For an SSH backend it also needs the user and a password or key.

## VayDNS SOCKS

### 1. Get Public Key

From server:

```bash
sudo dnstm tunnel status -t <tag>
```

Copy the public key (64 hex digits).

### 2. Connect

```bash
vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain DOMAIN -listen 127.0.0.1:1080
```

Or with key file:

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/server.pub ./
vaydns-client -udp 8.8.8.8:53 -pubkey-file server.pub -domain DOMAIN -listen 127.0.0.1:1080
```

When connecting to a VayDNS tunnel with dnstt-compat mode enabled, which is [deprecated](CONFIGURATION.md#deprecated-vaydns-settings), you can use either `vaydns-client` with `-dnstt-compat` or the standard `dnstt-client`:

```bash
# Using vaydns-client in compat mode
vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain DOMAIN -dnstt-compat -listen 127.0.0.1:1080

# Using dnstt-client (since server is in dnstt-compat mode)
dnstt-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY DOMAIN 127.0.0.1:1080
```

### 3. Test

```bash
curl -x socks5h://USER:PASSWORD@127.0.0.1:1080 https://httpbin.org/ip
```

## VayDNS SSH

### 1. Get Public Key

```bash
sudo dnstm tunnel status -t <tag>
```

### 2. Start Tunnel

```bash
vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain DOMAIN -listen 127.0.0.1:2222
```

### 3. SOCKS Proxy via SSH

```bash
ssh -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1
```

It prints nothing and keeps running. [Tunnel users](CLI.md#ssh-users) have no shell, so without `-N` it ends at once.

### 4. Test with curl

```bash
# Start SSH in the background, unless step 3 is still running
ssh -f -N -D 127.0.0.1:1080 -o HostKeyAlias=<tag> -p 2222 user@127.0.0.1
curl -x socks5h://127.0.0.1:1080 https://httpbin.org/ip
```

## DNS Resolvers

Use any public DNS resolver, for example:

- `8.8.8.8` (Google)
- `9.9.9.9` (Quad9)
- `1.1.1.1` (Cloudflare)

If UDP is blocked, use DNS-over-TLS or DNS-over-HTTPS:

- DNSTT and VayDNS: `-dot 8.8.8.8:853` or `-doh https://dns.google/dns-query`, in place of `-udp`
- VayDNS also has `-tcp 8.8.8.8:53`

A resolver can stop answering for a while after heavy use. Then take another one. For limits, short names and networks that filter, see [Resolvers](https://github.com/net2share/vaydns/blob/main/docs/resolvers.md) of VayDNS.

## Troubleshooting

### Connection Timeout

1. Verify server is running:

   ```bash
   sudo dnstm router status
   ```

2. Check server logs:

   ```bash
   sudo dnstm tunnel logs -t <tag>
   ```

3. For a SOCKS backend, check the proxy's log:

   ```bash
   sudo journalctl -u dnstm-socks
   ```

4. For VayDNS, check that the client uses the server's [settings](#vaydns-settings). The log of `vaydns-client` says what is wrong, and [Troubleshooting](https://github.com/net2share/vaydns/blob/main/docs/troubleshooting.md) of VayDNS what to do

5. Try a different DNS resolver (8.8.8.8 vs 1.1.1.1)

### Certificate Mismatch (Slipstream)

Copy the latest certificate from server:

```bash
scp root@server:/etc/dnstm/tunnels/<tag>/cert.pem ./cert.pem
```

### Wrong Public Key (DNSTT, VayDNS)

Get the correct key:

```bash
sudo dnstm tunnel status -t <tag>
```

### Slow Connection

Try another resolver first. For VayDNS, see [It is slow](https://github.com/net2share/vaydns/blob/main/docs/troubleshooting.md#it-is-slow).

### Slipstream Connection Disconnects

Check the client output for errors. Common issues:

- Certificate mismatch: re-copy the certificate
- DNS propagation: try a different resolver
- Server not running: check `sudo dnstm router status`
