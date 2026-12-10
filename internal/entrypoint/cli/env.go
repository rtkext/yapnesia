package cli

import (
	"context"
	"fmt"
	"os"

	"yapnesia/config"

	"github.com/urfave/cli/v3"
)

func EnvDocsCommand() *cli.Command {
	return &cli.Command{
		Name:    "env-docs",
		Aliases: []string{"docs-env"},
		Usage:   "Show environment variables documentation",
		Action: func(_ context.Context, cmd *cli.Command) error {
			docs, err := config.GetDescription()
			if err != nil {
				return fmt.Errorf("read environment documentation: %w", err)
			}
			_, err = fmt.Fprintln(cmd.Root().Writer, docs)
			return err
		},
	}
}

func EnvDocsMarkdownCommand() *cli.Command {
	return &cli.Command{
		Name:    "env-docs-md",
		Aliases: []string{"docs-env-md"},
		Usage:   "Generate Markdown documentation for environment variables",
		Flags:   []cli.Flag{envOutputFlag("ENV.md")},
		Action: func(_ context.Context, cmd *cli.Command) error {
			path := cmd.String("output")
			if current, err := os.ReadFile(path); err == nil && string(current) == config.GenerateEnvMarkdown() {
				_, err = fmt.Fprintf(cmd.Root().Writer, "Env documentation is up to date. No changes made to %s\n", path)
				return err
			}
			if err := config.WriteEnvMarkdown(path); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.Root().Writer, "Env documentation has been updated: %s\n", path)
			return err
		},
	}
}

func GenerateEnvCommand() *cli.Command {
	return &cli.Command{
		Name:    "generate-env",
		Aliases: []string{"gen-env"},
		Usage:   "Generate .env.example file from config struct",
		Flags:   []cli.Flag{envOutputFlag(".env.example")},
		Action: func(_ context.Context, cmd *cli.Command) error {
			path := cmd.String("output")
			if err := config.GenerateEnvExample(path); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.Root().Writer, "Successfully generated %s\n", path)
			return err
		},
	}
}

func envOutputFlag(defaultPath string) *cli.StringFlag {
	return &cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "Output file path", Value: defaultPath}
}
