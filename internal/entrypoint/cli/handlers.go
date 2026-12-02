package cli

import (
	"context"

	"github.com/urfave/cli/v3"
)

// RunCommand defines the 'run' command for running the application
func RunCommand() *cli.Command {
	return &cli.Command{
		Name:    "run",
		Aliases: []string{"r", "start"},
		Usage:   "Run the application",
		Action: func(_ context.Context, _ *cli.Command) error {
			return runApp()
		},
	}
}

// runApp starts the application using FX
func runApp() error {
	app := NewApp()
	app.Run()
	return nil
}
