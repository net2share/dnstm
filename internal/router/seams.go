package router

import "net/netip"

// AddressGoneHook, set by tests, replaces addressGone.
var AddressGoneHook func(addr netip.Addr) bool
