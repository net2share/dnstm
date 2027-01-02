//go:build !linux

package system

import "os/user"

func openAs(*user.User, string) error { return nil }
