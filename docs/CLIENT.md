# Client setup

How to use a tunnel from your computer. You need the link that `dnstm tunnel share` prints on the server, and a client program. For a browser, the tunnel should have the SSH backend, see [below](#a-tunnel-for-browsers). DNSTM and VayDNS have no app for phones.

**What others can see:** with plain DNS (`-udp`, `-tcp`, and always with Slipstream), your network can see the domain of the tunnel. `-doh` and `-dot` hide the domain, but not the amount of traffic. A tunnel does not make you anonymous: whoever runs the server can see which sites you connect to.

## A tunnel for browsers

Chrome and Firefox cannot log in to a SOCKS5 proxy. The built-in proxy of the `socks` backend has a login, so `curl` can use it, but browsers cannot. With the `ssh` backend, SSH on your computer gives the browser a proxy without a login, and the tunnel is still protected by a password. Do this once on the server:

1. Run `sudo dnstm ssh-users`. The first time, choose "Configure sshd hardening". It changes SSH for all logins of the server, also yours, so keep your session open until a new login works.
2. Choose "Create tunnel user", and give it a long random password. Such a user can only open tunnels.
3. Let the tunnel lead to SSH:
   - **If you have a tunnel already,** for example from the [Quick start](../README.md#quick-start), change `"backend": "socks"` to `"backend": "ssh"` as in [Change a setting](CONFIGURATION.md#change-a-setting). Its domain and key stay the same.
   - **If you have none yet,** add one:

     ```sh
     sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend ssh --domain t.example.com
     ```

There is a simpler way, but it is less safe: turn the login of the proxy off with `sudo dnstm backend auth -t socks --disable`. Everybody who can use a tunnel to this proxy then gets to the internet through your server. With Slipstream, knowing the domain is enough for that.

## 1. Get the link

On the server:

```sh
sudo dnstm tunnel share -t my-tunnel --readable
```

For a tunnel with the SSH backend, the link needs the tunnel user. This asks for the password:

```sh
sudo dnstm tunnel share -t my-tunnel --readable --user USER --password-stdin
```

It looks like this:

```txt
dnst://t.example.com/vaydns/socks?pubkey=ab3f…c8&record-type=txt&idle-timeout=10s&keepalive=2s&user=dnstm&password=secret#my-tunnel
```

| In the link | What it is |
| --- | --- |
| the name after `dnst://` | the domain of the tunnel |
| the two words after it | the transport (`vaydns`, `dnstt`, `slipstream`) and the backend (`socks`, `ssh`, `shadowsocks`, `custom`) |
| `domains` | further domains of the same tunnel, with commas between them (VayDNS) |
| `pubkey` | the public key of the server (VayDNS and DNSTT) |
| `user`, `password` | the login of the proxy or of SSH |
| `pk` | an SSH key instead of a password. Ask for the key file, or for a password |
| `cert` | the certificate of the server (Slipstream) |
| `method` | the encryption of Shadowsocks |
| the others | settings of VayDNS, see [below](#vaydns) |
| what follows the `#` | only a name for the tunnel |

Each value ends before the next `&`, and the last one before the `#`. The client programs on this page do not read the link: you copy its values into the commands. Some characters are written as codes, such as `%2B` for `+` and `%3D` for `=`. Write the real character then, but keep the code in an address such as `socks5h://…`.

**Keep the link private.** Everybody who has it can use the tunnel. Share the login of a tunnel user, never that of your own account.

A link with `/vaydns/reverse` is not for clients. It is for [the other server of a reverse tunnel](REVERSE.md).

## 2. Download the client

| Transport | Program | For |
| --- | --- | --- |
| VayDNS | [vaydns-client](https://github.com/net2share/vaydns/releases) | Linux, macOS, Windows, routers |
| DNSTT | [dnstt-client](https://github.com/net2share/dnstt/releases) | Linux, macOS, Windows |
| Slipstream | [slipstream-client](https://github.com/net2share/slipstream-rust-build/releases) | Linux on amd64 and arm64 |

The end of the file name says for which system it is. `darwin` is macOS, and `amd64` is right for most PCs. [This table](https://net2share.com/vaydns/getting-started/#1-get-the-programs) explains the others. For VayDNS, you can also [check the download](https://net2share.com/vaydns/getting-started/#check-the-download).

- **Linux and macOS:** rename the file to the name of the program, such as `vaydns-client`, and make it executable with `chmod +x vaydns-client`. Open a terminal in its folder.
- **Windows:** rename the file to `vaydns-client.exe`. Open its folder, type `cmd` into the address bar, and press Enter. Write the commands below without `./`.

## 3. Start the client

Use the domain and the public key from your link. The client keeps running, so leave the terminal open. The tunnel is then at `127.0.0.1`, port `7000`, on your computer.

### VayDNS

```sh
./vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain t.example.com -listen 127.0.0.1:7000
```

When it is connected, it says `session … ready`. If not, its log says what is wrong, see [Troubleshooting](https://net2share.com/vaydns/troubleshooting/) of VayDNS.

Add these values of the link to the command. You can leave out `record-type=txt`, `idle-timeout=10s` and `keepalive=2s`, because the client has the same defaults:

| In the link | In the command |
| --- | --- |
| `domains` | one more `-domain` for each of them, such as `-domain t.example.com -domain t.example.net`. Not with commas |
| `record-type`, if it is not `txt` | `-record-type`, with the value |
| `clientid-size`, `idle-timeout`, `keepalive` | the flag with the same name, with the value |
| `dnstt-compat=true` | `-dnstt-compat`, without a value |

- **Several domains** need `vaydns-client` v0.4.3 or later. It uses all of them at once: if one is blocked, open connections go on through the others. Older clients use only the last `-domain`, so give them only one.
- **In a network that lets only short names through,** add `-max-qname-len 61`. All domains in the command then need to be [short as well](CLI.md#short-names).
- **If a network blocks TXT records,** try another type, such as `-record-type https`. For `a`, the tunnel needs an MTU of at least 730 on the server. Tunnels that use `a` themselves, or the dnstt format, answer only their own type.

### DNSTT

```sh
./dnstt-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY t.example.com 127.0.0.1:7000
```

### Slipstream

First copy the certificate of the tunnel from the server, so that the client can check that it talks to your server. On the server, this shows it:

```sh
sudo cat /etc/dnstm/tunnels/my-tunnel/cert.pem
```

Save the text as `cert.pem` on your computer, and start the client:

```sh
./slipstream-client -d t.example.com -r 8.8.8.8:53 --cert cert.pem --tcp-listen-host 127.0.0.1 -l 7000
```

Without `--tcp-listen-host 127.0.0.1`, everybody in your network could use your end of the tunnel.

## 4. Use the tunnel

It depends on the backend, the second word after the domain in the link.

**Only TCP goes through the tunnel.** Most voice and video calls and many games need UDP, and do not work with the SOCKS and SSH backends. DNSTM has no UDP gateway (UDPGW).

### SOCKS

The tunnel leads to a SOCKS5 proxy with a user and a password. Test it in a second terminal:

```sh
curl --proxy socks5h://USER:PASSWORD@127.0.0.1:7000/ https://wtfismyip.com/text
```

It prints the address of the server.

Browsers can use this proxy only if its login is off, see [A tunnel for browsers](#a-tunnel-for-browsers). Then [set the browser](#set-the-browser) to port `7000`.

### SSH

SSH makes a SOCKS5 proxy without a login, which browsers can use. Keep the tunnel client running, and start this in a second terminal:

```sh
ssh -N -D 127.0.0.1:1080 -o HostKeyAlias=t.example.com -p 7000 USER@127.0.0.1
```

The first time, it asks whether you trust the server: answer with `yes`. After the password, it prints nothing and keeps running. Without `-N` it ends at once, because tunnel users have no shell. With a key instead of a password, add `-i KEYFILE`. If it says `Too many authentication failures`, your computer has offered its own SSH keys first: add `-o PubkeyAuthentication=no` to log in with the password.

Now [set the browser](#set-the-browser) to port `1080`. To test it in a third terminal:

```sh
curl --proxy socks5h://127.0.0.1:1080/ https://wtfismyip.com/text
```

### Shadowsocks

This is only for Slipstream tunnels. You also need `sslocal` from [shadowsocks-rust](https://github.com/shadowsocks/shadowsocks-rust/releases). On the server, `sudo dnstm backend status -t BACKEND` shows the password and the method.

```sh
./sslocal -s 127.0.0.1:7000 -k 'PASSWORD' -m METHOD -b 127.0.0.1:1080
```

Then [set the browser](#set-the-browser) to port `1080`.

### Custom

The tunnel leads to the address that the server has for this backend. Use `127.0.0.1`, port `7000`, in place of that address in your program.

### Set the browser

We describe Firefox, because it has a proxy setting of its own:

1. Open the settings, search for "proxy", and choose "Configure proxy".
2. Choose "Manual proxy configuration".
3. Set "SOCKS Host" to `127.0.0.1`, and "Port" to `1080`, or to `7000` if the text above says so.
4. Choose "SOCKS v5", and tick "Proxy DNS when using SOCKS v5".

The first website can take some seconds. To browse without the tunnel again, choose "No proxy".

Other programs that have a setting for a SOCKS5 proxy take the same address and port. Programs without such a setting do not use the tunnel.

## Resolvers

The address after `-udp` (or `-r`) is a DNS resolver. Any public one can work, for example `8.8.8.8` (Google), `9.9.9.9` (Quad9) or `1.1.1.1` (Cloudflare). If one does not work or is slow, try another one.

- **If plain DNS is blocked,** or to hide the domain from your network, use DNS over HTTPS or TLS in place of `-udp`: `-doh https://dns.google/dns-query` or `-dot 8.8.8.8:853`. That works with VayDNS and DNSTT.
- **VayDNS can also use TCP:** `-tcp 8.8.8.8:53`.
- **VayDNS can use several resolvers at once,** such as `-udp 8.8.8.8:53 -udp 1.1.1.1:53`. If one fails, the others go on.

A resolver can stop answering for some minutes after many queries. Then take another one. More about limits, short names and networks that filter is in [Resolvers](https://net2share.com/vaydns/resolvers/) of VayDNS.

## If it does not work

1. **Does the tunnel run?** On the server, `sudo dnstm router status` shows it, and `sudo dnstm tunnel logs -t my-tunnel` shows its log. If the address of the server has changed, run `sudo dnstm router restart`, and change the A record.
2. **Are the domain and the key right?** `sudo dnstm tunnel status -t my-tunnel` shows both. With Slipstream, copy `cert.pem` again.
3. **Do queries reach the server?** Ask it directly, from your own computer and not on the server, and in a network that does not filter DNS: `dig @203.0.113.2 t.example.com TXT`, with the address of your server and the domain of the tunnel. On Linux, `dig` is often in the package `dnsutils` or `bind-utils`.
   - An answer with `status: NXDOMAIN` is good: the tunnel has got the query.
   - `REFUSED` in multi mode: no tunnel that runs has this domain.
   - `timed out` or `no servers could be reached`: the tunnel does not run, the address is wrong, or a firewall stops the queries, often that of your server provider. If the provider does not open port 53, only a [reverse tunnel](REVERSE.md) is possible, with this server as the way out.
4. **Do the DNS records lead to the server?** See [DNS records](../README.md#1-set-the-dns-records). Changes can take some hours until all resolvers know them.
5. **Try another resolver,** and with VayDNS or DNSTT also `-doh` or `-dot`.
6. **The client is connected, but no site opens.** With SSH: does `ssh` accept the password, and is the client in the first terminal still running? With the `socks` backend: is the login right? `sudo dnstm backend status -t socks` shows it, and `sudo journalctl -u dnstm-socks` shows the log of the proxy. With Slipstream: does the domain have at most 33 characters?
7. **With VayDNS,** the log of the client names the reason. [Troubleshooting](https://net2share.com/vaydns/troubleshooting/) of VayDNS says what to do, also if the tunnel is slow.
