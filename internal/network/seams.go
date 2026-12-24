package network

import (
	"time"

	"github.com/net2share/dnstm/internal/seams"
)

// Set by tests, these replace the functions they are named after.
var (
	ExternalIPHook   func() (string, error)
	IsUplinkHook     func() bool
	CheckUDPPortHook func(port int) error
)

// waitWithHook is how long WaitForPortAvailable waits with a CheckUDPPortHook.
const waitWithHook = 200 * time.Millisecond

// routeTable is where defaultRouteIface looks.
var routeTable = "/proc/net/route"

func init() { seams.Paths(&firewalldMarks, &sysconfigDir, &routeTable) }
