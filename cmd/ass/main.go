package main

import (
	"context"
	"log"
	"os"

	"ass/config"
	startup "ass/internal/entrypoint/cli"
	"git.p.rtsl.onl/backend-platform/common/envgen"
	"github.com/urfave/cli/v3"
)

func main() {
	cliEntrypoint := &cli.Command{
		Name:    config.AppName(),
		Version: config.AppVersion(),
		Usage:   config.AppUsage(),
		Commands: []*cli.Command{
			startup.RunCommand(),
			startup.DaemonCommand(),
			envgen.EnvDocsCommand(config.GetDescription),
			envgen.EnvDocsMarkdownCommand(config.GenerateEnvMarkdown, config.WriteEnvMarkdown),
			envgen.GenerateEnvCommand(config.GenerateEnvExample),
		},
	}

	if err := cliEntrypoint.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}
