//go:build !darwin || !cgo

package cli

import (
	"context"
	"errors"

	"github.com/urfave/cli/v3"
)

func runDaemon(context.Context, *cli.Command) error {
	return errors.New("the quota widget requires macOS with cgo enabled")
}
