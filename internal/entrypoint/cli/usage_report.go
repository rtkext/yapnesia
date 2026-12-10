package cli

import (
	"fmt"
	"math"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/quotaview"
	widgets "yapnesia/pkg/tui"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type usageAccount struct {
	name     string
	snapshot entity.QuotaSnapshot
	inactive bool
}

var usageMuted = lipgloss.NewStyle().Foreground(lipgloss.Color("249"))

// A zero width denotes the existing unstyled, unwrapped output for pipes.
func renderUsage(now time.Time, width int, billing string, accounts []usageAccount) string {
	var report strings.Builder
	bold := lipgloss.NewStyle().Bold(true)
	title := "Plan usage"
	if width > 0 {
		title = bold.Foreground(lipgloss.Color("75")).Render(title)
	}
	fmt.Fprintln(&report, wrapUsageLine(title, width, 0))
	if width > 0 {
		fmt.Fprintln(&report, usageMuted.Render(strings.Repeat("─", min(width, 70))))
	}
	if billing != "" {
		if width > 0 {
			billing = bold.Render(billing)
		}
		fmt.Fprintf(&report, "\n%s\n", wrapUsageLine(billing, width, 0))
	}
	for _, account := range accounts {
		heading := cleanUsageText(account.name + " quota")
		if width > 0 {
			heading = bold.Render(heading)
		}
		if account.inactive {
			status := " · inactive"
			if width > 0 {
				status = usageMuted.Render(status)
			}
			heading += status
		}
		fmt.Fprintf(&report, "\n%s\n", wrapUsageLine(heading, width, 0))
		for _, row := range quotaview.AccountRows(account.snapshot, account.inactive, now) {
			if row.Window == nil {
				line := cleanUsageText(row.Text)
				if width > 0 {
					line = usageMuted.Render(line)
				}
				fmt.Fprintln(&report, wrapUsageLine(line, width, 2))
				continue
			}
			line := quotaview.FormatWindow(row.Text, row.Window, now)
			fmt.Fprintln(&report, renderUsageWindow(line, row.Window.RemainingPercent != nil, width))
		}
	}
	return report.String()
}

func renderUsageWindow(window quotaview.WindowText, known bool, width int) string {
	label := cleanUsageText(window.Label)
	if width == 0 {
		return label + "  " + window.Usage + "  " + window.Reset
	}
	line := label + "  " + window.Usage
	if width >= 24 {
		label += strings.Repeat(" ", max(0, 7-ansi.StringWidth(label)))
		barWidth := min(12, width-ansi.StringWidth(label)-15)
		if barWidth >= 5 {
			bar := usageMuted.Render(strings.Repeat("─", barWidth))
			if known {
				fill, track := quotaview.ProgressColors(window.Used)
				bar = widgets.ProgressBar(barWidth, window.Used/100, fill, track)
			}
			line = fmt.Sprintf("%s  %s  %9s", label, bar, window.Usage)
		}
	}
	if ansi.StringWidth(line)+2+ansi.StringWidth(window.Reset)+2 <= width {
		return wrapUsageLine(line+"  "+usageMuted.Render(window.Reset), width, 2)
	}
	return wrapUsageLine(line, width, 2) + "\n" + wrapUsageLine(usageMuted.Render(window.Reset), width, 4)
}

func cleanUsageText(text string) string {
	return widgets.RenderRow([]widgets.Cell{{Text: text}}, math.MaxInt)
}

func wrapUsageLine(text string, width, indent int) string {
	if width <= 0 {
		return text
	}
	indent = min(indent, width-1)
	prefix := strings.Repeat(" ", indent)
	return prefix + strings.ReplaceAll(ansi.Wrap(text, width-indent, ""), "\n", "\n"+prefix)
}
