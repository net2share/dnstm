package handlers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

// statusRecorder also records what is done.
type statusRecorder struct{ recorder }

func (r *statusRecorder) Status(m string) { r.calls = append(r.calls, "status: "+m) }

// programState is what a server has of a program.
type programState struct {
	exits    bool   // the config has the way out of a reverse tunnel
	recorded string // version in versions.json: old, pinned or none
	disk     string // version in the bin folder; "private" is the pinned one, for root only
}

var transportOf = map[binary.BinaryType]config.TransportType{
	binary.BinaryVayDNSServer: config.TransportVayDNS, binary.BinarySlipstreamServer: config.TransportSlipstream, binary.BinaryDNSTTServer: config.TransportDNSTT,
}

// programServer returns a function that runs a command on a server with this
// state of one program and the pinned version of the others. It returns what the
// command did with the program: "get" it, "keep" the copy it looked at, or "-".
func programServer(t *testing.T) (run func(t *testing.T, command string, bin binary.BinaryType, s programState) (did, recorded string, out []string, err error)) {
	t.Helper()
	// Test programs install below the folder with the next go.mod.
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", nil, 0644); err != nil {
		t.Fatal(err)
	}
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, name, _ := strings.Cut(r.URL.Path, "/")
		got = append(got, name)
		fmt.Fprintf(w, "#!/bin/sh\necho %s\n", binary.DefaultBinaries[binary.BinaryType(name)].PinnedVersion)
	}))
	t.Cleanup(server.Close)
	defs := maps.Clone(binary.DefaultBinaries)
	t.Cleanup(func() { binary.DefaultBinaries = defs })
	binary.DefaultBinaries = map[binary.BinaryType]binary.BinaryDef{}
	for name, def := range defs {
		def.EnvVar, def.URLPattern, def.ChecksumURL, def.SHA256, def.Archive = "", server.URL+"/"+string(name), "", nil, false
		binary.DefaultBinaries[name] = def
	}
	dir := filepath.Dir(binary.NewDefaultManager().InstalledPath("x"))
	defer func(old string) { t.Cleanup(func() { updater.BinDir = old }) }(updater.BinDir)
	updater.BinDir = dir
	defer func(old time.Duration) { t.Cleanup(func() { exitWait = old }) }(exitWait)
	exitWait = 0

	return func(t *testing.T, command string, bin binary.BinaryType, s programState) (string, string, []string, error) {
		t.Helper()
		cfg := &config.Config{Route: config.RouteConfig{Mode: "multi"}}
		if s.exits && command != "join" {
			cfg.Exits = reverseConfig("multi").Exits
		}
		running := []string{"dnstm-reverse@home", "dnstm-reverse@new", "dnstm-dnsrouter"}
		reverseServer(t, cfg, nil, running, nil)
		up := service.State{Active: true}
		fakeReverse(t, map[string]service.State{running[0]: up, running[1]: up, running[2]: up}, map[string]*reversesvc.State{"home": {}, "new": {}})

		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		manifest := updater.NewManifest()
		put := func(name binary.BinaryType, recorded, disk string) {
			path, pinned, mode := filepath.Join(dir, string(name)), binary.DefaultBinaries[name].PinnedVersion, os.FileMode(0755)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			version := map[string]string{"old": "v0.0.1", "pinned": pinned, "private": pinned}
			if manifest.Remove(string(name)); recorded != "" {
				manifest.SetVersion(string(name), version[recorded])
			}
			if disk == "private" {
				mode = 0700
			}
			if disk != "" {
				err := os.WriteFile(path, fmt.Appendf(nil, "#!/bin/sh\necho %s\n", version[disk]), mode)
				if err := cmp.Or(err, os.Chmod(path, mode)); err != nil { // whatever the umask is
					t.Fatal(err)
				}
			}
		}
		put(binary.BinaryVayDNSClient, "", "")
		if s.exits {
			put(binary.BinaryVayDNSClient, "pinned", "pinned")
		}
		for _, def := range binary.ServerBinaries() {
			put(def.Type, "pinned", "pinned")
		}
		put(bin, s.recorded, s.disk)
		if err := manifest.Save(); err != nil {
			t.Fatal(err)
		}

		got = nil
		out := &statusRecorder{}
		ctx := &actions.Context{Output: out, Values: map[string]any{"tag": "home", "binaries": true, "force": true}}
		var err error
		switch command {
		case "install", "install --redownload": // as HandleInstall, which also changes the system
			install := transport.EnsureInstalled
			if command != "install" {
				install = transport.Redownload
			}
			downloaded := map[binary.BinaryType]bool{}
			for _, b := range append(binariesFor(cfg), binary.BinarySSHTunUser) {
				if downloaded[b], err = install(b, out.Status); err != nil {
					break
				}
			}
			recordInstalledBinaries(ctx, downloaded)
		case "update":
			err = HandleUpdate(ctx)
		case "update --check":
			ctx.Values["check"] = true
			err = HandleUpdate(ctx)
		case "start":
			err = HandleReverseStart(ctx)
		case "join":
			ctx.Values["tag"] = "new"
			ctx.Args = []string{"dnst://n.example.com/vaydns/reverse?pubkey=" + hexKey + "&secret=" + hexKey + "#new"}
			err = HandleReverseJoin(ctx)
		case "config load":
			data, e := json.Marshal(cfg)
			file := filepath.Join(t.TempDir(), "new.json")
			if e := cmp.Or(e, os.WriteFile(file, data, 0600)); e != nil {
				t.Fatal(e)
			}
			ctx.Args = []string{file}
			err = HandleConfigLoad(ctx)
		case "tunnel add":
			var b binary.BinaryType
			if b, err = transport.EnsureTransportBinariesInstalled(transportOf[bin]); b != "" {
				recordInstalledBinaries(ctx, map[binary.BinaryType]bool{b: true})
			}
		default:
			t.Fatal(command)
		}

		did := "-"
		for _, line := range out.calls {
			if line == "status: "+string(bin)+" already installed" || line == "status: "+string(bin)+" ready" {
				did = "keep"
			}
		}
		for _, name := range got {
			if name == string(bin) {
				did = "get"
			} else if command != "install --redownload" {
				t.Errorf("downloads %s", name)
			}
		}
		after, loadErr := updater.LoadManifest()
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		return did, after.GetVersion(string(bin)), out.calls, err
	}
}

// What each command does with a program, by what the server has of it. Every
// server gets the servers of the tunnels and sshtun-user; vaydns-client is only
// for a way out of a reverse tunnel.
func TestWhoGetsWhichProgram(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no builds for this CPU")
	}
	run := programServer(t)
	var everywhere []binary.BinaryType
	for _, def := range binary.ServerBinaries() {
		everywhere = append(everywhere, def.Type)
	}
	onDemand := []binary.BinaryType{binary.BinaryVayDNSClient}

	for _, tt := range []struct {
		name     string
		programs []binary.BinaryType
		state    programState
		// What they do: install, install --redownload, update, and those that
		// need a way out (reverse join, reverse start) or may (config load).
		install, redownload, update, reverse string
	}{
		{"not needed, missing", onDemand, programState{false, "", ""}, "-", "-", "-", "-"},
		{"not needed, not dnstm's", onDemand, programState{false, "", "old"}, "-", "-", "-", "-"},
		{"not needed, dnstm's", onDemand, programState{false, "pinned", "pinned"}, "-", "-", "-", "-"},
		{"not needed, dnstm's, older", onDemand, programState{false, "old", "old"}, "-", "-", "get", "-"},
		{"not needed, dnstm's, gone", onDemand, programState{false, "pinned", ""}, "-", "-", "get", "-"},
		{"needed, missing", onDemand, programState{true, "", ""}, "get", "get", "get", "get"},
		{"needed, gone", onDemand, programState{true, "pinned", ""}, "get", "get", "get", "get"},
		{"needed, not dnstm's", onDemand, programState{true, "", "pinned"}, "keep", "get", "get", "keep"},
		{"needed, not dnstm's, older", onDemand, programState{true, "", "old"}, "keep", "get", "get", "get"},
		{"needed, older", onDemand, programState{true, "old", "old"}, "keep", "get", "get", "get"},
		{"needed, current", onDemand, programState{true, "pinned", "pinned"}, "keep", "get", "-", "keep"},
		{"needed, for root only", onDemand, programState{true, "pinned", "private"}, "keep", "get", "-", "get"},

		{"missing", everywhere, programState{false, "", ""}, "get", "get", "get", "-"},
		{"gone", everywhere, programState{true, "pinned", ""}, "get", "get", "get", "-"},
		{"not dnstm's", everywhere, programState{false, "", "pinned"}, "keep", "get", "get", "-"},
		{"older", everywhere, programState{false, "old", "old"}, "keep", "get", "get", "-"},
		{"current", everywhere, programState{true, "pinned", "pinned"}, "keep", "get", "-", "-"},
		{"for root only", everywhere, programState{false, "pinned", "private"}, "keep", "get", "-", "-"},
	} {
		for _, bin := range tt.programs {
			pinned := binary.DefaultBinaries[bin].PinnedVersion
			commands := map[string]string{"install": tt.install, "install --redownload": tt.redownload, "update": tt.update, "update --check": "-", "config load": tt.reverse}
			if tt.state.exits {
				commands["start"], commands["join"] = tt.reverse, tt.reverse
			}
			if transportOf[bin] != "" {
				commands["tunnel add"] = "-" // one that is there stays as it is
				if tt.state.disk == "" {
					commands["tunnel add"] = "get"
				}
			}
			for command, want := range commands {
				t.Run(tt.name+"/"+string(bin)+"/"+command, func(t *testing.T) {
					did, recorded, out, err := run(t, command, bin, tt.state)
					// These two name the servers that are missing, and do nothing.
					missing := tt.state.disk == "" && (command == "config load" || command == "join") && bin != binary.BinaryVayDNSClient && bin != binary.BinarySSHTunUser
					if (err != nil) != missing || missing && !strings.Contains(err.Error(), string(bin)) {
						t.Errorf("error %v", err)
					}
					if did != want {
						t.Errorf("%s, want %s; it says %q", did, want, out)
					}
					wantRecorded := map[string]string{"old": "v0.0.1", "pinned": pinned}[tt.state.recorded]
					switch {
					case want == "get":
						wantRecorded = pinned
					case tt.state.disk == "" && strings.HasPrefix(command, "install"):
						wantRecorded = ""
					}
					if recorded != wantRecorded {
						t.Errorf("versions.json has %q, want %q", recorded, wantRecorded)
					}
					if command == "update --check" && strings.Contains(strings.Join(out, "\n"), string(bin)) != (tt.update == "get") {
						t.Errorf("it says %q", out)
					}
				})
			}
		}
	}
}
