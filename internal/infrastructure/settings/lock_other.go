//go:build !darwin

package settings

import "context"

// shortcut: the daemon only shares the config across processes on macOS.
func lockConfigWrite(context.Context, string) (func(), error) { return func() {}, nil }
