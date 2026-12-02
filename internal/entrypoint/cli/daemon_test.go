//go:build !darwin || !cgo

package cli

import (
	"strings"
	"testing"
)

func TestDaemonRequiresMacOSWithCgo(t *testing.T) {
	err := DaemonCommand().Run(t.Context(), []string{"daemon"})
	if err == nil || !strings.Contains(err.Error(), "requires macOS with cgo enabled") {
		t.Fatalf("daemon error = %v, want the platform requirement", err)
	}
}
