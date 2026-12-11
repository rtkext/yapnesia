package cli

import "github.com/urfave/cli/v3"

func DaemonCommand() *cli.Command {
	return &cli.Command{
		Name:   "daemon",
		Usage:  "Manage the macOS quota widget (default: start)",
		Action: runDaemon,
		Commands: []*cli.Command{
			{Name: "start", Usage: "Start the detached widget", Action: runDaemon},
			{Name: "stop", Usage: "Stop the widget until the next TUI launch", Action: runDaemon},
			{Name: "status", Usage: "Show the widget's current PID", Action: runDaemon},
			{Name: "disable", Usage: "Stop the widget and disable it in config", Action: runDaemon},
			{Name: "_widget", Hidden: true, Action: runDaemon},
		},
	}
}
