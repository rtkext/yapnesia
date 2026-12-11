//go:build !darwin || !cgo

package cli

import (
	"context"
	"errors"

	"yapnesia/internal/application/usecases"

	"github.com/urfave/cli/v3"
)

func runDaemon(context.Context, *cli.Command) error {
	return errors.New("the quota widget requires macOS with cgo enabled")
}

func nativeWidgetSync(usecases.SettingsUseCase) func(context.Context) error { return nil }
