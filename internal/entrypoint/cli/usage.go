package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/entrypoint/quotaview"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
)

func UsageCommand() *cli.Command {
	return &cli.Command{
		Name:  "usage",
		Usage: "Print account quotas and OpenRouter billing once",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Present() {
				return fmt.Errorf("unexpected argument %q; see yapnesia usage --help", cmd.Args().First())
			}
			var adapters quotaAdapters
			var brands agentBrands
			var funds ports.OpenRouterFundsRepository
			if err := NewApp(fx.NopLogger, fx.Populate(&adapters, &brands, &funds)).Err(); err != nil {
				return err
			}
			readers, err := adapters.readers()
			if err != nil {
				return err
			}
			return writeUsage(ctx, cmd.Root().Writer, readers, brands, funds)
		},
	}
}

func writeUsage(ctx context.Context, out io.Writer, readers []ports.QuotaProvider, brands agentBrands, funds ports.OpenRouterFundsRepository) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	accounts := make([]usageAccount, len(readers))
	var wg sync.WaitGroup
	var billing quotaview.OpenRouterReading
	wg.Go(func() { billing = billing.Refresh(ctx, funds) })
	for i, entry := range readers {
		wg.Go(func() {
			snapshot, err := entry.Reader.Read(ctx)
			accounts[i] = usageAccount{name: brands.forSource(entry.Source).Name, snapshot: snapshot, inactive: err != nil}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}

	if tty, ok := out.(term.File); ok && term.IsTerminal(tty.Fd()) {
		width, _, err := term.GetSize(tty.Fd())
		if err != nil || width < 1 {
			width = 80
		}
		report := renderUsage(time.Now(), width, billing.Line(), accounts)
		colors := colorprofile.NewWriter(out, os.Environ())
		if os.Getenv("NO_COLOR") != "" || colors.Profile <= colorprofile.ASCII {
			_, err = io.WriteString(out, ansi.Strip(report))
		} else {
			_, err = colors.WriteString(report)
		}
		return err
	}
	_, err := io.WriteString(out, renderUsage(time.Now(), 0, billing.Line(), accounts))
	return err
}
