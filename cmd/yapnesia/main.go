package main

import (
	"context"
	"log"
	"os"

	"yapnesia/config"
	startup "yapnesia/internal/entrypoint/cli"

	"github.com/urfave/cli/v3"
)

func newCommand() *cli.Command {
	return &cli.Command{
		Name:    config.AppName(),
		Version: config.AppVersion(),
		Usage:   config.AppUsage(),
		Action:  startup.RunTUI,
		Commands: []*cli.Command{
			startup.RunCommand(),
			startup.UsageCommand(),
			startup.DaemonCommand(),
			startup.EnvDocsCommand(),
			startup.EnvDocsMarkdownCommand(),
			startup.GenerateEnvCommand(),
		},
	}
}

func main() {
	if err := newCommand().Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}
