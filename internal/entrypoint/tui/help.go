package tui

import (
	widgets "yapnesia/pkg/tui"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const helpText = `Navigation
Tab / Shift+Tab       Switch between the list and the preview
h / ←, l / →         Focus the list or preview
j / ↓, k / ↑         Move the selection or scroll the focused pane
gg / G               Jump to the start or end of the focused pane
PgUp / PgDn          Scroll the preview by a page
Space                Expand or collapse the selected session group
Enter                Resume from the list; choose a link in the preview
Mouse                Click to focus or select; wheel to scroll
Drag                 Resize at the divider; select text inside the preview
y                    Copy selected preview text; Esc clears selection

Search
/                    Search titles and projects; Enter includes transcripts
                     % matches any text, _ matches one character
:c                   Clear search and restore activity order
:fa codex             Filter by agent; :fa alone clears the filter
:search               Search for matching episodes inside sessions

Commands
:                    Open the command line; Enter runs, Esc cancels
:help                 Show this guide
:p                    Toggle the Markdown preview
:o                    Toggle nonempty tool calls and results
:related              Find related sessions
:config               Edit settings and provider paths
:stats                Show token usage and cache statistics
:usage / :quota       Show account quotas; press r there to refresh
:resume               Resume or copy the selected main session's command
:delete               Delete the selected main session after confirmation
:q / Ctrl+C           Quit`

func (m *model) openHelp() {
	m.closeInput()
	m.settings.mode = helpMode
	m.help = viewport.New()
	m.help.SoftWrap = true
	m.resizeHelp()
	m.help.SetContent(helpText)
}

func (m *model) resizeHelp() {
	m.help.SetWidth(min(76, max(1, m.width-6)))
	m.help.SetHeight(max(1, m.height-4))
	m.help.SetYOffset(m.help.YOffset())
}

func (m *model) updateHelp(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "esc" {
		m.closeInput()
		return nil
	}
	var cmd tea.Cmd
	m.help, cmd = m.help.Update(msg)
	return cmd
}

func (m *model) helpPopup(background string) string {
	if m.height < 6 {
		return widgets.RenderPopup(background, "Help · Esc", m.width, m.height)
	}
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")).Render("Help")
	footer := widgets.RenderRow([]widgets.Cell{{Text: "↑↓/jk Scroll · PgUp/PgDn · Esc Close"}}, m.help.Width())
	return widgets.RenderPopup(background, title+"\n"+m.help.View()+"\n"+footer, m.width, m.height)
}
