# Development Guide

This document describes development practices for dnstm.

For setting up the testing environment and running tests, see the [Testing Guide](TESTING.md).

## Binary Version Pinning

The versions of dnstt-server, slipstream-server, vaydns-server, vaydns-client, ssserver and sshtun-user are pinned in the codebase, so each dnstm release installs exact versions. dnstt-server comes from the [dnstt fork](https://github.com/net2share/dnstt)'s releases, which build each signed upstream tag under the same name.

### How It Works

Binary definitions in `internal/binary/binary.go` include a `PinnedVersion` field:

```go
BinarySlipstreamServer: {
    Type:          BinarySlipstreamServer,
    URLPattern:    "https://github.com/.../releases/download/{version}/slipstream-server-{os}-{arch}",
    PinnedVersion: "v2026.12.24.1",
    // ...
},
```

The update system compares installed versions (from `/etc/dnstm/versions.json`) against these pinned versions. Only dnstm's own version is checked via GitHub API.

### Checksums

Every download is checked against a SHA-256. For net2share's own binaries it comes from the same release, which catches a damaged download. shadowsocks-rust is a third party, so the hashes of its pinned version are in the code: a release whose files are replaced later is refused, even if its checksum files are replaced too. A binary named by a `DNSTM_*_PATH` variable is used as it is, whatever its version and hash.

### Updating Binary Versions

To update a transport binary version:

1. Update the `PinnedVersion` in `internal/binary/binary.go`. vaydns-server and vaydns-client have the same one
2. For shadowsocks-rust, also update `shadowsocksSHA256` there, with the SHA-256 of each platform's archive. Download the archives and compare their hashes with the published `.sha256` files
3. Update the test expectations in `internal/binary/binary_test.go` if URL patterns changed
4. Release a new dnstm version

Users running `dnstm update` will then receive the new binary versions. When `dnstm update` updates dnstm itself (without `--self`), it runs the new version's `apply-upgrades` and then its `update --binaries --force`, so the new pins apply in the same run. Older dnstm binaries call these two commands, so every release must keep them working.

### OpenSSL in slipstream

The slipstream binaries include their own copy of OpenSSL, which system updates do not reach. Every Monday, the "OpenSSL in slipstream" workflow compares it with the latest release of its series and fails if it is older. Then raise the version in [slipstream-rust-build](https://github.com/net2share/slipstream-rust-build), release it, pin that release here, and release dnstm.

To check by hand, run `./scripts/check-openssl.sh`. It does not notice when the series itself goes out of support (3.5: April 2030), and GitHub stops scheduled workflows after 60 days without activity in the repository.

### Version Manifest

The manifest at `/etc/dnstm/versions.json` tracks installed binary versions:

```json
{
  "versions": {
    "dnstt-server": "v1.20260501.0",
    "slipstream-server": "v2026.12.24.1",
    "vaydns-server": "v0.4.1",
    "ssserver": "v1.25.0",
    "sshtun-user": "v0.3.16"
  },
  "updated_at": "2026-12-21T10:00:00Z"
}
```

It records only what dnstm downloaded: `dnstm install` (and `tunnel add`) record the pinned version of each binary they download, keep the entry of a binary that was already there, and drop the entry of a binary that is missing. `dnstm update` treats a binary with no entry, or not on disk, as unknown and installs the pinned version. vaydns-client is only for servers that are the way out of a reverse tunnel: `reverse join` installs it, and update leaves it alone where dnstm did not install it and the config has no `exits`. Each binary update updates its entry.

`dnstm install` with the configuration present but required transport binaries missing (for example after an install that failed at a download) runs the whole install again, keeping the configuration and mode.

## Building

```bash
# Build the binary (includes version info from git)
make build

# Build and show version
make dev-build

# Install to /usr/local/bin
make install
```

## Releases

[release-please](https://github.com/googleapis/release-please) keeps a release pull request open on `main`, with the version and `CHANGELOG.md` taken from the conventional commit messages. Merging it (`.github/workflows/release-please.yml`):

1. Tags the version and creates the release as a draft
2. Runs the tests of `test.yml` on the tag
3. Builds the binaries for amd64, arm64, 386 and armv7
4. Uploads them with their SHA-256 files and publishes the release

Servers are offered the version only once it is published. If a job fails, the release stays a draft: use "Re-run failed jobs", since a new run of the whole workflow does not see the release as created. `dnstm update` does not cross a major version, so a new major version needs its own upgrade path.

## Code Style

```bash
# Format code
make fmt

# Run linter
make lint

# Check for issues (format + lint + unit tests)
make check
```

## Writing Tests

### Unit Test Example

```go
func TestValidateTag(t *testing.T) {
    tests := []struct {
        tag     string
        wantErr bool
    }{
        {tag: "my-tunnel", wantErr: false},
        {tag: "My_Tunnel", wantErr: true},
    }

    for _, tt := range tests {
        t.Run(tt.tag, func(t *testing.T) {
            err := ValidateTag(tt.tag)
            if (err != nil) != tt.wantErr {
                t.Errorf("ValidateTag(%q) error = %v, wantErr %v",
                    tt.tag, err, tt.wantErr)
            }
        })
    }
}
```

### Integration Test Example

```go
func TestBackendAdd(t *testing.T) {
    env := NewTestEnv(t)

    cfg := env.DefaultConfig()
    cfg.Backends = append(cfg.Backends, config.BackendConfig{
        Tag:     "my-backend",
        Type:    config.BackendCustom,
        Address: "192.168.1.1:8080",
    })

    if err := env.WriteConfig(cfg); err != nil {
        t.Fatalf("failed to write config: %v", err)
    }

    loaded, err := env.ReadConfig()
    if err != nil {
        t.Fatalf("failed to read config: %v", err)
    }

    if loaded.GetBackendByTag("my-backend") == nil {
        t.Error("backend not found")
    }
}
```

### E2E Test Example

```go
func TestSlipstream_LocalMode(t *testing.T) {
    env := NewE2EEnv(t)

    // Generate certificate
    certPath, keyPath := generateCert(t, env)

    // Start server and client
    serverPort := startServer(t, env, certPath, keyPath)
    clientPort := startClient(t, env, serverPort)

    // Test connectivity
    err := env.TestSOCKSProxy(
        "127.0.0.1:"+itoa(clientPort),
    )
    if err != nil {
        t.Errorf("SOCKS test failed: %v", err)
    }
}
```

## Test Utilities

### Port Allocation

```go
import "github.com/net2share/dnstm/internal/testutil"

port, err := testutil.AllocatePort()
err := testutil.WaitForPort(port, 5*time.Second)
```

### Test Environment

```go
import "github.com/net2share/dnstm/internal/testutil"

env := testutil.NewTestEnv(t)

// Write config
env.WriteConfig(cfg)

// Read config
loaded, err := env.ReadConfig()
```

Run commands without systemd: `testutil.FakeServer(t, active, broken)` puts temporary directories in place of `/etc/dnstm` and the units, and a script in place of `systemctl`, and returns what it was asked to do.

## Action System

dnstm uses a unified action system for both CLI and interactive menu modes.

### Defining an Action

```go
Register(&Action{
    ID:           ActionBackendAdd,
    Parent:       ActionBackend,
    Use:          "add",
    Short:        "Add a new backend",
    RequiresRoot: true,
    Exclusive:    true, // changes the server: holds the lock while it runs
    // Inputs are ordered for interactive flow: type → tag → type-specific fields
    Inputs: []InputField{
        {
            Name:      "type",
            Label:     "Backend Type",
            Type:      InputTypeSelect,
            Required:  true,
            Options:   BackendTypeOptions(),
        },
        {
            Name:      "tag",
            Label:     "Tag",
            ShortFlag: 't',
            Type:      InputTypeText,
        },
        {
            Name:      "address",
            Label:     "Address",
            Type:      InputTypeText,
            Required:  true,
            ShowIf: func(ctx *Context) bool {
                return ctx.GetString("type") == "custom"
            },
        },
    },
})
```

Set `Exclusive` on every action that changes the server, so two never run at once, and `RequiresInstalled` on those that need the transport binaries. `Confirm` asks in the menu and needs `--force` on the command line.

The handler is registered in `internal/handlers`:

```go
func init() {
    actions.SetBackendHandler(actions.ActionBackendAdd, HandleBackendAdd)
}
```

### Input Types

- `InputTypeText` - Text input field
- `InputTypePassword` - Hidden text input; the CLI also gets a `--<name>-stdin` flag
- `InputTypeNumber` - Numeric input
- `InputTypeSelect` - Single-select dropdown
- `InputTypeBool` - Boolean flag (CLI-only)
- `InputTypeList` - Text for several values, separated by commas; the flag can be repeated

### Conditional Inputs

Use `ShowIf` to conditionally show inputs based on previous selections:

```go
{
    Name:  "password",
    Label: "Password",
    ShowIf: func(ctx *Context) bool {
        return ctx.GetString("type") == "shadowsocks"
    },
}
```

### Default Values

```go
{
    Name:    "port",
    Label:   "Port",
    Default: "5310",
}

// Or dynamic defaults
{
    Name:        "tag",
    Label:       "Tag",
    DefaultFunc: func(ctx *Context) string {
        return generateUniqueTag()
    },
}
```
