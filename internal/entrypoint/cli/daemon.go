package cli

import "github.com/urfave/cli/v3"

func DaemonCommand() *cli.Command {
	return &cli.Command{
		Name:   "daemon",
		Usage:  "Show the macOS notch quota widget until interrupted",
		Action: runDaemon,
	}
}
