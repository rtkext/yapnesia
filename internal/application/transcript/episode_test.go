package transcript_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

func TestBuildEpisodesKeepsFollowUpsAndRequiresExplicitBoundaries(t *testing.T) {
	message := func(role, body string) entity.SessionEntry {
		return entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: role, Text: body}
	}
	entries := []entity.SessionEntry{
		message("assistant", "Existing context"),
		message("user", "Добавь дату"),
		message("assistant", "Что насчёт формата?"),
		message("user", "Формат произвольный"),
		message("assistant", "Готово. Формат сохраняется."),
		message("user", "Формат всё ещё сбрасывается"),
		message("assistant", "Тестирую исправление.\n\n```text\nDone. New task: code is not dialogue\n```\n\n    Done."),
		{Kind: entity.SessionEntryToolResult, Text: "Done. New task: tool is not dialogue", ToolName: "exec", CallID: "call-1"},
		message("user", "Отдельная задача: добавь поиск"),
		message("assistant", "Да, готово. Поиск работает."),
		message("user", "Спасибо!"),
		message("user", "New task: add caching"),
		message("assistant", "Not done yet."),
	}
	got, err := transcript.BuildEpisodes(t.Context(), entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d episodes, want 3", len(got))
	}
	if got[0].Completed || !got[1].Completed || got[2].Completed {
		t.Fatalf("wrong completion states: %v, %v, %v", got[0].Completed, got[1].Completed, got[2].Completed)
	}
	if got[0].Intent != "Добавь дату" || len(got[0].Turns) != 4 || got[0].Turns[0].Chunks[0].Span.Entry != 0 {
		t.Fatalf("initial context or follow-ups were lost: %+v", got[0])
	}
	tool := got[0].Turns[3].Chunks[len(got[0].Turns[3].Chunks)-1]
	if tool.Span.Kind != entity.EpisodeToolResult || tool.Span.CallID != "call-1" || tool.Text != "exec" {
		t.Fatalf("tool evidence must keep its type and ID, not index raw output: %+v", tool)
	}
}

func TestBuildEpisodesDoesNotInterpretTruncatedOrIndentedTextAsDialogue(t *testing.T) {
	got, err := transcript.BuildEpisodes(t.Context(), []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Role: "user", Text: "Почини обработку"},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: strings.Repeat("x", 4096) + "Done."},
		{Kind: entity.SessionEntryMessage, Role: "user", Text: "    New task: this is an indented example"},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "Example output:\n\n    Done."},
	})
	if err != nil || len(got) != 1 || got[0].Completed {
		t.Fatalf("code and arbitrary chunk boundaries are not dialogue: %d episodes, err %v", len(got), err)
	}
}

func TestBuildEpisodesPreservesSearchableUTF8Spans(t *testing.T) {
	body := "Смотри `src/журнал.go`\n\n~~~go\nfunc OpenJournal() {}\n~~~\n\n" + strings.Repeat("ёж", 2200)
	got, err := transcript.BuildEpisodes(t.Context(), []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Role: "system", Text: "excluded"},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: body},
	})
	if err != nil || len(got) != 1 || len(got[0].Turns) != 1 {
		t.Fatalf("got %d episodes, err %v", len(got), err)
	}
	foundFile, foundSymbol := false, false
	var reconstructed strings.Builder
	for _, chunk := range got[0].Turns[0].Chunks {
		span := chunk.Span
		if span.Entry != 1 || span.Start < 0 || span.End > len(body) ||
			span.End <= span.Start || !utf8.ValidString(body[span.Start:span.End]) {
			t.Fatalf("invalid evidence span: %+v", span)
		}
		if span.End-span.Start > 4096 {
			t.Fatalf("chunk is not bounded: %d bytes", span.End-span.Start)
		}
		reconstructed.WriteString(body[span.Start:span.End])
		for _, ref := range chunk.References {
			foundFile = foundFile || ref.Kind == entity.EpisodeFile && ref.Value == "src/журнал.go"
			foundSymbol = foundSymbol || ref.Kind == entity.EpisodeSymbol && ref.Value == "OpenJournal"
		}
	}
	if !foundFile || !foundSymbol || !strings.HasSuffix(reconstructed.String(), strings.Repeat("ёж", 2200)) {
		t.Fatal("structural references or middle/long prose were lost")
	}
}

func TestBuildEpisodesEmptyAndCanceled(t *testing.T) {
	if got, err := transcript.BuildEpisodes(t.Context(), nil); err != nil || len(got) != 0 {
		t.Fatalf("empty history: %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := transcript.BuildEpisodes(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
}
