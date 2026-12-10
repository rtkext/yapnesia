package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type episodeSearchFixture struct {
	testSessionIndex
	query func(context.Context, string, int) (entity.EpisodeSearchResult, error)
	open  func(context.Context, entity.EpisodeAnchor) (entity.SessionInspection, error)
}

func (i episodeSearchFixture) SearchEpisodes(ctx context.Context, query string, limit int) (entity.EpisodeSearchResult, error) {
	return i.query(ctx, query, limit)
}

func (i episodeSearchFixture) OpenEpisode(ctx context.Context, anchor entity.EpisodeAnchor) (entity.SessionInspection, error) {
	return i.open(ctx, anchor)
}

func typeEpisodeQuery(m *model, query string) {
	for _, r := range query {
		_, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestEpisodeWorkspaceSubmitsARevisedQueryAndShowsMatchingEpisodes(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 25})
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.Local)
	m.activityNow = now
	m.settings.table.DateMode = entity.DateRelative
	m.brands[entity.SessionSourceCodex] = entity.AgentBrand{Source: entity.SessionSourceCodex, Name: "Codex", Color: "39"}
	meta := row("Ranked session")
	a := entity.EpisodeAnchor{
		Scope: entity.SessionIndexScope{Source: meta.Ref.Source, StoreID: "test-store"}, SessionID: meta.Ref.ID, Revision: "r1",
		Span: entity.EpisodeSpan{Entry: 0, Kind: entity.EpisodeText, Role: "user", End: len("Matching episode one")},
	}
	b := a
	b.Episode, b.Span.Entry = 2, 2
	var queries []string
	m.index = episodeSearchFixture{
		query: func(_ context.Context, query string, _ int) (entity.EpisodeSearchResult, error) {
			queries = append(queries, query)
			return entity.EpisodeSearchResult{Hits: []entity.EpisodeHit{
				{Anchor: a, SessionTitle: meta.Title, Activity: now.Add(-7 * time.Minute), FirstEntry: 0, LastEntry: 0},
				{Anchor: b, SessionTitle: meta.Title, Activity: now.Add(-7 * time.Minute), FirstEntry: 2, LastEntry: 2},
			}}, nil
		},
		open: func(_ context.Context, target entity.EpisodeAnchor) (entity.SessionInspection, error) {
			if target != a {
				t.Fatalf("preview read the wrong scoped selection: %+v", target)
			}
			return entity.SessionInspection{Metadata: meta, Revision: a.Revision, Entries: []entity.SessionEntry{
				{Kind: entity.SessionEntryMessage, Role: "user", Text: "Matching episode one"},
				{Kind: entity.SessionEntryMessage, Role: "user", Text: "Unrelated middle episode"},
				{Kind: entity.SessionEntryMessage, Role: "user", Text: "Matching episode two"},
			}}, nil
		},
	}
	enterCommand(m, "search")
	m.activityNow = now
	typeEpisodeQuery(m, "match")
	if len(queries) != 0 {
		t.Fatal("opening or typing must not submit a query")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, deliver(t, m, cmd))
	raw := m.View().Content
	view := ansi.Strip(raw)
	if strings.Count(view, meta.Title) != 1 || !strings.Contains(view, "Matching episode one") ||
		!strings.Contains(view, "Matching episode two") || strings.Contains(view, "Unrelated middle episode") ||
		!strings.Contains(view, "7m ago") || !strings.Contains(raw, "38;5;39") {
		t.Fatalf("wanted one dated and branded session with both matching episodes: %q", raw)
	}
	typeEpisodeQuery(m, " again")
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, deliver(t, m, cmd))
	if strings.Join(queries, "|") != "match|match again" {
		t.Fatalf("edited query did not resubmit: %v", queries)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(ansi.Strip(m.View().Content), "› Preview") {
		t.Fatal("Tab did not give preview focus")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Unrelated middle episode") {
		t.Fatalf("full session omitted nonmatching episodes: %q", view)
	}
}

func TestEpisodeWorkspaceIgnoresResultsFromSupersededSubmission(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 20})
	m.index = episodeSearchFixture{
		query: func(ctx context.Context, query string, _ int) (entity.EpisodeSearchResult, error) {
			if query == "first" && !errors.Is(ctx.Err(), context.Canceled) {
				t.Fatal("resubmitting did not cancel the first query")
			}
			return entity.EpisodeSearchResult{Hits: []entity.EpisodeHit{{SessionTitle: "Result for " + query}}}, nil
		},
	}
	enterCommand(m, "search")
	typeEpisodeQuery(m, "first")
	_, first := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	typeEpisodeQuery(m, " revised")
	_, second := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, second)
	deliver(t, m, first)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Result for first revised") || strings.Contains(view, "Result for first ·") {
		t.Fatalf("the old result replaced the revised query: %q", view)
	}
}

func TestEpisodeSearchOpensLateEvidenceWithoutChangingSessionSelection(t *testing.T) {
	initial := row("Original session")
	m := testModel(t, transcript(initial, "user", "Original transcript"))
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 18})
	loadInitialSession(t, m)
	prefix := strings.Repeat("Earlier unrelated line.\n\n", 50)
	// The match is in a later chunk of a fence. Standalone Markdown would
	// interpret this part as an HTML comment and hide the original evidence.
	prefix += "```text\n"
	match := "<!-- ExactEvidence -->\n"
	anchor := entity.EpisodeAnchor{
		Scope:     entity.SessionIndexScope{Source: initial.Ref.Source, StoreID: "different-store"},
		SessionID: initial.Ref.ID, Revision: "indexed",
		Span: entity.EpisodeSpan{Entry: 0, Kind: entity.EpisodeCode, Role: "assistant", Start: len(prefix), End: len(prefix) + len(match)},
	}
	m.index = episodeSearchFixture{
		query: func(_ context.Context, query string, limit int) (entity.EpisodeSearchResult, error) {
			if query != "ExactEvidence" || limit <= 0 {
				t.Fatalf("unexpected search %q limit %d", query, limit)
			}
			return entity.EpisodeSearchResult{Pending: true, Hits: []entity.EpisodeHit{{
				Anchor: anchor, Intent: "Find the sample implementation", Snippet: match,
			}}}, nil
		},
		open: func(_ context.Context, target entity.EpisodeAnchor) (entity.SessionInspection, error) {
			if target != anchor {
				t.Fatalf("did not preserve exact scoped anchor: %+v", target)
			}
			inspection := transcript(initial, "assistant", prefix+match+"```\n\nSubsequent context.")
			inspection.Revision = anchor.Revision
			return inspection, nil
		},
	}
	enterCommand(m, "search")
	typeEpisodeQuery(m, "ExactEvidence")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, deliver(t, m, cmd))
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Find the sample implementation") || !strings.Contains(view, "Indexing") {
		t.Fatalf("expected ranked results and coverage: %q", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "ExactEvidence") || !strings.Contains(view, "Match") ||
		strings.Contains(view, "Find the sample implementation") {
		t.Fatalf("did not land at the code evidence: %q", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.selectedItem().ref != initial.Ref || !strings.Contains(ansi.Strip(m.View().Content), "Original transcript") {
		t.Fatal("episode navigation changed the underlying session")
	}
}

func TestEpisodeSearchReportsStaleEvidence(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 18})
	m.index = episodeSearchFixture{
		query: func(context.Context, string, int) (entity.EpisodeSearchResult, error) {
			return entity.EpisodeSearchResult{Hits: []entity.EpisodeHit{{Intent: "Earlier evidence"}}}, nil
		},
		open: func(context.Context, entity.EpisodeAnchor) (entity.SessionInspection, error) {
			return entity.SessionInspection{}, ports.ErrEpisodeEvidenceStale
		},
	}
	enterCommand(m, "search")
	typeEpisodeQuery(m, "earlier")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, deliver(t, m, cmd))
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, ports.ErrEpisodeEvidenceStale.Error()) || !strings.Contains(view, "Earlier evidence") {
		t.Fatal("stale evidence was not reported")
	}
}
