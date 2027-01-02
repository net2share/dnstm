# Development Guide

How to build DNSTM, add a command, update the pinned programs and release. For tests, see the [Testing Guide](TESTING.md).

## Building

You need Go 1.26 or newer and `make`.

```sh
make build    # builds ./dnstm, with the version from git
```

`make install` builds and copies it to `/usr/local/bin`.

> **Warning:** use `make install` only on a test server. It replaces the installed `dnstm`, and the next `dnstm` command run as root runs its [upgrade steps](ARCHITECTURE.md#upgrades), which change the server.

Before you commit:

```sh
make fmt      # format (needs goimports)
make lint     # go vet and staticcheck
make check    # fmt, lint and unit tests
```

CI checks more than this: see [CI](TESTING.md#ci).

## Code Layout

| Folder                                   | Content                                                        |
| ---------------------------------------- | -------------------------------------------------------------- |
| `cmd/`                                   | Command line, built from the actions                           |
| `internal/actions/`                      | Every command: its name, inputs and questions                  |
| `internal/handlers/`                     | What the commands do, and the upgrade steps                    |
| `internal/menu/`, `internal/ui/`         | Interactive menu                                               |
| `internal/config/`                       | `config.json`                                                  |
| `internal/router/`, `internal/transport/` | Tunnels, modes and their systemd units                        |
| `internal/dnsrouter/`                    | DNS router of multi mode                                       |
| `internal/proxy/`, `internal/socks/`     | Built-in SOCKS proxy                                           |
| `internal/reverse/`, `internal/reversesvc/` | Reverse tunnels and their services                          |
| `internal/binary/`, `internal/updater/`  | Downloads and updates of programs                              |
| `internal/system/`, `internal/service/`, `internal/network/` | Users, systemd, firewall                   |
| `internal/certs/`, `internal/keys/`      | Certificates and keys of tunnels                               |
| `internal/clientcfg/`                    | `dnst://` links                                                |
| `internal/testutil/`, `internal/golden/` | Test helpers                                                   |

## Actions

The command line and the menu share one list of actions. An action is defined once in `internal/actions`:

```go
Register(&Action{
    ID:           ActionBackendAdd,
    Parent:       ActionBackend,
    Use:          "add",
    Short:        "Add a new backend",
    RequiresRoot: true,
    Exclusive:    true, // changes the server: holds the lock while it runs
    // In the order in which the menu asks
    Inputs: []InputField{
        {
            Name:     "type",
            Label:    "Backend Type",
            Type:     InputTypeSelect,
            Required: true,
            Options:  BackendTypeOptions(),
        },
        {
            Name:  "address",
            Label: "Address",
            Type:  InputTypeText,
            ShowIf: func(ctx *Context) bool {
                return ctx.GetString("type") == "custom"
            },
        },
    },
})
```

Its handler is set in `internal/handlers`:

```go
func init() {
    actions.SetBackendHandler(actions.ActionBackendAdd, HandleBackendAdd)
}
```

### Adding a Command

1. Add its ID to `internal/actions/ids.go`.
2. Register the action, and set its handler.
3. If it changes the server, set `Exclusive`, so that two changes never run at once, and add it to the list in `internal/actions/exclusive_test.go`.
4. Add it to the menu in `internal/menu`. The command line picks up a new action by itself, but the main menu and the Tunnels, Reverse tunnels, Backends and Router menus are built by hand.
5. If it shows its result in its own info or progress view, add it to `isInfoViewAction` in `internal/menu/adapter.go`.

### Fields

| Field               | Meaning                                                              |
| ------------------- | -------------------------------------------------------------------- |
| `RequiresRoot`      | Refused without root                                                 |
| `RequiresInstalled` | Refused while a transport binary is missing                          |
| `Confirm`           | The menu asks first; the command line needs `--force`                |
| `MenuConfirm`       | A question that only the menu asks                                   |
| `ShowIf`            | The menu asks for this input only if true. The command line has the flag anyway, so the handler must check it |
| `Default`           | Preset value, in the menu and as the flag's default                  |
| `DefaultFunc`       | Preset value that is computed, in the menu only                      |
| `InteractiveOnly`   | No command line flag                                                 |

### Input Types

- `InputTypeText`: text
- `InputTypePassword`: hidden text; the command line also gets a `--<name>-stdin` flag
- `InputTypeNumber`: number
- `InputTypeSelect`: one choice from a list
- `InputTypeBool`: flag, on the command line only
- `InputTypeList`: several values, separated by commas; the flag can be repeated

## Pinned Programs

Each DNSTM release installs exact versions of dnstt-server, slipstream-server, vaydns-server, vaydns-client, ssserver and sshtun-user. They are pinned in `internal/binary/binary.go`:

```go
BinarySlipstreamServer: {
    Type:          BinarySlipstreamServer,
    URLPattern:    "https://github.com/.../releases/download/{version}/slipstream-server-{os}-{arch}",
    PinnedVersion: "v2026.12.24.1",
    // ...
},
```

dnstt-server comes from the releases of the [dnstt fork](https://github.com/net2share/dnstt), which build each signed upstream tag under the same name.

### Updating a Version

1. Change `PinnedVersion` in `internal/binary/binary.go`. Server and client are separate entries (dnstt, slipstream, vaydns, ssserver and sslocal): give both the same version.
2. For shadowsocks-rust, also update `shadowsocksSHA256` there, with the SHA-256 of each platform's archive. Download the archives and compare their hashes with the published `.sha256` files.
3. Update `internal/binary/binary_test.go` if it fails: it names the shadowsocks-rust version.
4. Release a new DNSTM version.

`dnstm update` then installs the new versions. When it updates `dnstm` itself (without `--self`), it runs the new version's `apply-upgrades` and then its `update --binaries --force`, so the new pins apply in the same run. Older `dnstm` versions call these two commands, so **every release must keep them working**.

### Adding a Transport

1. In `internal/config/tunnel.go`, add its constant, declared like the others there, and its settings. Their key in the config file is the name of the transport.
2. In `internal/binary/binary.go`, add its server, named `TRANSPORT-server`: the `BinaryType`, the entry in `DefaultBinaries`, and the one in `Managed`.
3. In `internal/transport`, add it to `transportServers` (`install.go`) and `planTunnel` (`builder.go`).
4. Run `go test ./cmd ./internal/...` on linux/amd64. Many more places must know a transport, and most of them give no error if they do not. `TestEveryTransport` in `internal/handlers/transports_test.go` asks them, and names those that do not know the new one.
5. The tests do not know settings that only this transport has, nor the documentation.

### Checksums

Every download is checked against a SHA-256. For net2share's own programs it comes from the same release, which catches a damaged download. shadowsocks-rust is a third party, so the hashes of its pinned version are in the code: a release whose files are replaced later is refused, even if its checksum files are replaced too. A program named by a `DNSTM_*_PATH` variable is used as it is, whatever its version and hash.

### Version Manifest

`/etc/dnstm/versions.json` records the installed versions:

```json
{
  "versions": {
    "dnstt-server": "v1.20260501.0",
    "slipstream-server": "v2026.12.24.1",
    "vaydns-server": "v0.4.3",
    "ssserver": "v1.25.0",
    "sshtun-user": "v0.3.17"
  },
  "updated_at": "2026-12-21T10:00:00Z"
}
```

`dnstm install`, `tunnel add` and `reverse join` record the pinned version of each program they download. A program that was already there keeps its entry. `dnstm update` installs the pinned version of a program that is missing or has no entry. An entry such as `"vaydns-server (did not work)": "v0.4.1"` is a version that `update` could not keep, see [Updating the programs](ARCHITECTURE.md#updating-the-programs).

`vaydns-client` is only for a server that is the way out of a reverse tunnel. `reverse join` installs it. `dnstm update` leaves it alone if DNSTM did not install it and the config has no `exits`. In the code, such a program is marked `OnDemand` and listed in `Managed` in `internal/binary/binary.go`, and `servicesUsing` in `internal/updater/service.go` says which services need it.

### OpenSSL in slipstream

The slipstream binaries include their own copy of OpenSSL, which system updates do not reach. Every Monday, the "OpenSSL in slipstream" workflow compares it with the latest release of its series and fails if it is older. Then raise the version in [slipstream-rust-build](https://github.com/net2share/slipstream-rust-build), release it, pin that release here, and release DNSTM.

To check by hand, run `./scripts/check-openssl.sh`. It does not notice when the series itself goes out of support (3.5: April 2030), and GitHub stops scheduled workflows after 60 days without activity in the repository.

## Releases

[release-please](https://github.com/googleapis/release-please) keeps a release pull request open on `main`, with the version and `CHANGELOG.md` taken from the conventional commit messages. When it is merged, `.github/workflows/release-please.yml`:

1. Tags the version and creates the release as a draft
2. Runs the tests of `test.yml` on the tag
3. Builds the binaries for amd64, arm64, 386 and armv7
4. Uploads them with their SHA-256 files and `THIRD-PARTY.txt`, the licenses of the libraries, and publishes the release

Servers are offered the version only once it is published. If a job fails, the release stays a draft: use "Re-run failed jobs", since a new run of the whole workflow does not see the release as created. `dnstm update` does not cross a major version, so a new major version needs its own upgrade path.
