package tui

import (
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"

	"github.com/charmbracelet/x/ansi"
)

func TestAgentFilterKeepsOnlyMatchingSessionsUntilCleared(t *testing.T) {
	other, codex := row("other-session"), row("codex-session")
	other.Ref.Source = "claude"
	m := testModel(t, transcript(other, "assistant", "Other transcript"), transcript(codex, "assistant", "Codex transcript"))
	loadInitialSession(t, m)
	view := func() string { return ansi.Strip(m.View().Content) }

	cmd := enterCommand(m, "fa CoDeX")
	if cmd == nil {
		t.Fatalf("filtering out the selection should load the first matching transcript: %q", view())
	}
	deliver(t, m, cmd)
	if got := view(); !strings.Contains(got, "codex-session") || strings.Contains(got, "other-session") || !strings.Contains(got, "Codex transcript") {
		t.Fatalf("expected just Codex sessions and the new preview: %q", got)
	}
	_, cmd = m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{other, codex}})
	if got := view(); cmd != nil || strings.Contains(got, "other-session") || !strings.Contains(got, "1/1") {
		t.Fatalf("catalog refresh lost the filter or reloaded the unchanged selection: %q", got)
	}

	for _, reset := range []string{"fa", `fa ""`, "fa   "} {
		if cmd := enterCommand(m, reset); cmd != nil {
			t.Fatalf("%q reloaded a selection that remained visible", reset)
		}
		if got := view(); !strings.Contains(got, "other-session") || !strings.Contains(got, "codex-session") || !strings.Contains(got, "Codex transcript") || strings.Contains(got, "Agent: codex") {
			t.Fatalf("%q should clear the filter without changing the selection: %q", reset, got)
		}
		enterCommand(m, "fa codex")
	}

	enterCommand(m, "fa unknown")
	if got := view(); !strings.Contains(got, "No matching sessions") || strings.Contains(got, "Codex transcript") {
		t.Fatalf("an unmatched filter should leave an empty list and no stale preview: %q", got)
	}
}
