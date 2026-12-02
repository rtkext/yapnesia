package usecases_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"ass/internal/application/ports"
	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
)

func TestSearchPattern(t *testing.T) {
	for _, tc := range []struct {
		pattern, field string
		want           bool
	}{
		{"", "docker", false},
		{"ДОКЕР", "запустили докер", true},
		{"docker[1].*", "found Docker[1].* in title", true},
		{"docker[1].*", "docker1-xy", false},
		{"%docker%build%", "DOCKER\nthen build", true},
		{"%docker%build%", "build before docker", false},
		{"docker%", "prefix docker build", false},
		{"worker_", "Workerя", true},
		{"worker_", "worker12", false},
		{`foo\_bar\%`, "hash foo_bar% value", true},
		{`foo\_bar\%`, "foo-barX", false},
		{`%\_\%%`, "100_% done", true},
		{`C:\\work`, `path C:\work\repo`, true},
	} {
		pattern, err := usecases.CompileSearchPattern(tc.pattern)
		if err != nil || pattern.Match(tc.field) != tc.want {
			t.Errorf("%q matching %q: want %v (err %v)", tc.pattern, tc.field, tc.want, err)
		}
	}
}

type transcriptSearchStub struct{}

func (transcriptSearchStub) Source() entity.SessionSource { return entity.SessionSourceCodex }

func (transcriptSearchStub) MatchTranscripts(_ context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	message := func(role, body string) entity.SessionEntry {
		return entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: role, Text: body}
	}
	files := map[string][]entity.SessionEntry{
		"visible":  {message("user", "<INSTRUCTIONS>rules</INSTRUCTIONS>\nvisible NEEDLE here")},
		"preamble": {message("user", "# AGENTS.md instructions\n<INSTRUCTIONS>needle</INSTRUCTIONS>\nordinary text")},
		"system":   {message("system", "needle")},
		"tool":     {{Kind: entity.SessionEntryToolResult, Text: "needle"}},
		"split":    {message("user", "nee"), message("assistant", "dle")},
	}
	var found []string
	for _, id := range ids {
		for _, entry := range files[id] {
			if match(entry) {
				found = append(found, id)
				break
			}
		}
	}
	return found, errors.New("one file unavailable")
}

func TestSessionSearchFindsOnlyVisibleMessageTextAndKeepsPartialMatches(t *testing.T) {
	search := usecases.NewSessionSearchUseCase([]ports.SessionTranscriptRepository{transcriptSearchStub{}})
	pattern, err := usecases.CompileSearchPattern("needle")
	if err != nil {
		t.Fatal(err)
	}
	var refs []entity.SessionRef
	for _, id := range []string{"visible", "preamble", "system", "tool", "split", "missing"} {
		refs = append(refs, entity.SessionRef{Source: entity.SessionSourceCodex, ID: id})
	}
	hits, err := search.Execute(t.Context(), pattern, refs)
	if err == nil || !reflect.DeepEqual(hits, map[entity.SessionRef]bool{refs[0]: true}) {
		t.Fatalf("expected just the visible match and a partial error, got %v, %v", hits, err)
	}
}
