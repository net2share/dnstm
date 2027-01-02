# Testing Guide

How to test DNSTM. For the build, the code layout and releases, see the [Development Guide](DEVELOPMENT.md).

> **Warning:** the [remote tests](#remote-e2e-tests) (`scripts/remote-e2e.sh`) erase DNSTM on the server they run against: all its tunnels, keys and backends. Use only a test server.

## Test Levels

| Level       | Where                                          | What it tests                                                   | Speed |
| ----------- | ---------------------------------------------- | --------------------------------------------------------------- | ----- |
| Unit        | `*_test.go` next to the code, in `cmd/` and `internal/` | Single functions and handlers                          | Fast  |
| Integration | `tests/integration/`                           | Writing and reading the config (no CLI commands, no systemd)    | Fast  |
| E2E         | `tests/e2e/`                                   | Real tunnels on this computer, with the real tunnel programs    | Slow  |
| Remote E2E  | `scripts/remote-e2e.sh`                        | A full server and real DNS (**erases DNSTM on the server**)     | Slow  |

## Running Tests

| Command                 | What it runs                    | Needs                |
| ----------------------- | ------------------------------- | -------------------- |
| `make test`             | Unit and integration            |                      |
| `make test-unit`        | Unit only                       |                      |
| `make test-integration` | Integration only                |                      |
| `make test-e2e`         | E2E                             | Internet (first run) |
| `make test-all`         | Unit, integration and E2E       | Internet (first run) |
| `make test-coverage`    | Unit tests, with `coverage.html` |                     |

None of these needs root or systemd. To run one package:

```sh
go test -v ./internal/config/...
```

## E2E Tests

E2E tests run only on Linux amd64 or arm64, because Slipstream has no other builds.

The first run downloads the programs to `tests/.testbin/`:

- `dnstt-client`, `dnstt-server` from [net2share/dnstt](https://github.com/net2share/dnstt/releases)
- `slipstream-client`, `slipstream-server` from [net2share/slipstream-rust-build](https://github.com/net2share/slipstream-rust-build/releases)
- `vaydns-client`, `vaydns-server` from [net2share/vaydns](https://github.com/net2share/vaydns/releases)
- `sslocal`, `ssserver` from [shadowsocks-rust](https://github.com/shadowsocks/shadowsocks-rust/releases)

Later runs use these files, whatever their version. **After you change a pinned version, delete `tests/.testbin/`** (`make clean` does it), or the old program is tested.

### Your Own Binaries

These variables name a program to use instead. A path that does not exist is ignored.

| Variable                            | Program           |
| ----------------------------------- | ----------------- |
| `DNSTM_DNSTT_SERVER_PATH`           | dnstt-server      |
| `DNSTM_SLIPSTREAM_SERVER_PATH`      | slipstream-server |
| `DNSTM_VAYDNS_SERVER_PATH`          | vaydns-server     |
| `DNSTM_SSSERVER_PATH`               | ssserver          |
| `DNSTM_SSHTUN_USER_PATH`            | sshtun-user (the E2E tests do not use it) |
| `DNSTM_TEST_DNSTT_CLIENT_PATH`      | dnstt-client      |
| `DNSTM_TEST_SLIPSTREAM_CLIENT_PATH` | slipstream-client |
| `DNSTM_TEST_VAYDNS_CLIENT_PATH`     | vaydns-client     |
| `DNSTM_TEST_SSLOCAL_PATH`           | sslocal           |

`dnstm` itself reads the variables without `TEST` too, and on the way out of a reverse tunnel also `DNSTM_TEST_VAYDNS_CLIENT_PATH`. The others with `TEST` are only for tests.

```sh
export DNSTM_TEST_VAYDNS_CLIENT_PATH=/path/to/vaydns-client
make test-e2e
```

### When a Run Fails

- **A download fails:** the output names the program. Check the internet connection, or set the variable above.
- **Timeout:** `make test-e2e` stops after 5 minutes. For more time, run `go test -v -timeout 10m ./tests/e2e/...`.

## Writing Tests

Follow the tests that are there:

- **Unit tests:** table tests next to the code.
- **Integration tests:** `NewTestEnv(t)` in [tests/integration/helpers_test.go](../tests/integration/helpers_test.go) gives a temporary config folder, with `DefaultConfig`, `WriteConfig` and `ReadConfig`.
- **E2E tests:** `NewE2EEnv(t)` in [tests/e2e/helpers_test.go](../tests/e2e/helpers_test.go). Start programs with `env.Start(cmd)`, so that they are stopped after the test. [slipstream_test.go](../tests/e2e/slipstream_test.go) is a complete example.

Shared helpers:

- `internal/testutil`: `AllocatePort`, `WaitForPort`, `WaitForUDPPort`, and `NewTestEnv` for a temporary config.
- `internal/testutil`, without systemd: `testutil.FakeServer(t, active, broken)` puts temporary directories in place of `/etc/dnstm` and the units, and a script in place of `systemctl`, and returns what it was asked to do.
- `internal/ui/uitest`: answers the menu's dialogs.
- `internal/golden`: compares output with files in `testdata/` (see below).

## Server formats

Existing servers, and the tool that will migrate them to the next major version, read what DNSTM writes. The files in `internal/*/testdata/` fix these formats, and a test fails when one changes.

| Files                                                       | What they fix                                   |
| ----------------------------------------------------------- | ----------------------------------------------- |
| `internal/{transport,proxy,dnsrouter,reversesvc}/testdata/` | systemd units and the Shadowsocks `config.json` |
| `internal/config/testdata/config-fields.txt`                | The fields of `/etc/dnstm/config.json`          |
| `internal/handlers/testdata/upgrade-steps.txt`              | The upgrade steps and their order               |
| `internal/handlers/testdata/server-names.txt`               | Paths, unit names, backend and transport types  |
| `internal/network/testdata/firewall-marks.txt`              | How DNSTM marks its firewall rules              |
| `internal/updater/testdata/versions.json`                   | Installed versions file, written by go-corelib  |

If you meant the change:

1. Check that existing servers get it, usually with an [upgrade step](ARCHITECTURE.md#upgrades). A new config field needs a step too, because older versions use the number of steps to notice a newer one. Only add steps at the end: servers record how many have run, so a moved or removed step is skipped or runs twice.
2. Update the files and check their diff:
   ```sh
   UPDATE_GOLDEN=1 go test ./internal/...
   ```
3. Say in the pull request that the format changed, so that the migration tool can follow.

## CI

`.github/workflows/ci.yml` runs on pull requests and on `main`. It builds every release architecture and calls `test.yml`, which runs:

- gofmt, `go vet`, staticcheck, deadcode, govulncheck and shellcheck
- `scripts/third-party.sh`, which fails if a library has no license
- the unit tests with `-race`, and again for linux/386 (which has fewer transports)
- the integration and E2E tests

A release must pass `test.yml` too (see [Releases](DEVELOPMENT.md#releases)).

## Remote E2E Tests

> **Warning:** every phase runs `dnstm uninstall -f` on the server. This deletes all its tunnels, keys and backends. The script also replaces `/usr/local/bin/dnstm` with a build of your code. Use only a test server.

`scripts/remote-e2e.sh` builds DNSTM, copies it to a server, installs it, creates Slipstream and DNSTT tunnels and connects to them through a public resolver. It does not test VayDNS tunnels or custom backends; the local E2E tests cover VayDNS.

### You Need

On your computer:

- `go`, `jq`, `curl`, `ssh`, `scp`
- `slipstream-client`, `dnstt-client` and `sslocal` in `$PATH`. After `make test-e2e` they are in `tests/.testbin/`: `export PATH="$PWD/tests/.testbin:$PATH"`

The test server:

- Linux amd64 or arm64, with `curl` and `jq`
- SSH login as root. The tests of SSH tunnels also log in as `root@127.0.0.1` through the tunnel, so the server must accept one of your default SSH keys.
- Five test domains whose NS records point to the server

### Setup

```sh
cp scripts/e2e-config.json.example scripts/e2e-config.json
```

Then fill it in. Git ignores this file, which holds passwords.

```json
{
  "ssh_target": "root@host-or-ssh-alias",
  "dns_resolver": "8.8.8.8",
  "domains": {
    "dnstt_socks": "dnstt-socks.example.com",
    "dnstt_ssh": "dnstt-ssh.example.com",
    "slip_socks": "slip-socks.example.com",
    "slip_ssh": "slip-ssh.example.com",
    "slip_ss": "slip-ss.example.com"
  },
  "shadowsocks": {
    "multi": { "method": "aes-256-gcm", "password": "..." },
    "single": { "method": "chacha20-ietf-poly1305", "password": "..." }
  },
  "socks_auth": {
    "user": "your-socks-user",
    "password": "your-socks-password"
  }
}
```

- `ssh_target`: SSH alias or `root@host` (required)
- `dns_resolver`: resolver for the clients (default: `8.8.8.8`)
- `socks_auth`: optional. With it, the `single` and `config-reload` phases also test the SOCKS login.

### Run

```sh
./scripts/remote-e2e.sh                      # All phases
./scripts/remote-e2e.sh --phase multi        # One phase
./scripts/remote-e2e.sh -c my-config.json    # Another config file
```

| Phase           | What it tests                                                                           |
| --------------- | --------------------------------------------------------------------------------------- |
| `single`        | Fresh install, `tunnel add` for the five tunnels, each one in single mode, SOCKS login  |
| `multi`         | Multi mode set up with `config load`, three tunnels                                     |
| `mode-switch`   | Multi mode to single mode and back                                                      |
| `config-load`   | Fresh install, then `config load` with the multi config                                 |
| `config-reload` | `config load` of a single config (with SOCKS login) over a multi setup, and the cleanup |

Each phase sets up what it needs, so it can run alone.

| Tunnel      | Transport  | Backend     | Test method                            |
| ----------- | ---------- | ----------- | -------------------------------------- |
| slip-socks  | Slipstream | SOCKS       | `slipstream-client` → curl             |
| slip-ssh    | Slipstream | SSH         | `slipstream-client` → `ssh -D` → curl  |
| slip-ss     | Slipstream | Shadowsocks | `slipstream-client` → `sslocal` → curl |
| dnstt-socks | DNSTT      | SOCKS       | `dnstt-client` → curl                  |
| dnstt-ssh   | DNSTT      | SSH         | `dnstt-client` → `ssh -D` → curl       |

A test passes when `https://httpbin.org/ip`, fetched through the tunnel, shows the server's public IP. A failed test is counted and the run goes on. Client programs use local ports from 10801 up and are stopped after each test.

### Output

At the end, the script writes `temp/e2e-connections.md` with the connection commands for each tunnel on the server, their public keys and the Shadowsocks password. Certificates go to `temp/certs/`.
