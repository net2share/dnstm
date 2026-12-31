package reversesvc

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/reverse"
)

// State is what a running service says about itself. It is in a file that
// systemd deletes when the service stops.
type State struct {
	// Servers are the outside servers that are connected. Only the inside
	// has them, and nothing else.
	Servers []reverse.Server `json:"servers,omitempty"`

	// Number is the one that the inside server knows this server by.
	Number uint64 `json:"number,omitempty"`
	// Problem is what is wrong, or "" while the tunnel works.
	Problem string `json:"problem,omitempty"`
	// Hint is what the admin should know also while the tunnel works.
	Hint string `json:"hint,omitempty"`
	// First says that Problem is from the first moment, when the tunnel could
	// not work yet.
	First bool `json:"first,omitempty"`
	// Since is when the tunnel began to work, or stopped working.
	Since time.Time `json:"since,omitzero"`
}

// Number is a server's number as people see it, also in the log.
func Number(n uint64) string { return fmt.Sprintf("%016x", n) }

// runDir is where systemd makes each unit's RuntimeDirectory. It is a variable
// so tests can point it at a temporary directory.
var runDir = "/run"

// StatePath is in the unit's RuntimeDirectory.
func StatePath(tag string) string {
	return filepath.Join(runDir, ServiceName(tag), "state.json")
}

func (s *State) write(tag string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(StatePath(tag), data, 0600)
}

// maxState is more than hundreds of servers need.
const maxState = 64 << 10

// ReadState returns the state of a service that runs. The dnstm user can write
// anything into the file, so its texts lose what a terminal would act on.
func ReadState(tag string) (*State, error) {
	data, err := fsutil.ReadRegularFileMax(StatePath(tag), maxState)
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	s.Problem, s.Hint = printable(s.Problem), printable(s.Hint)
	return &s, nil
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}
