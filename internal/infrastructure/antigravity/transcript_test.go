package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

func transcriptFixture(t *testing.T, data string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestTranscriptNormalizesNativeRecords(t *testing.T) {
	root := transcriptFixture(t, `{"step_index":0,"type":"USER_INPUT","source":"SYSTEM","created_at":"2026-10-25T18:00:00Z","content":"injected instructions"}
{"step_index":1,"type":"USER_INPUT","source":"USER_IMPLICIT","content":"implicit instructions"}
{"step_index":2,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"2026-10-25T18:00:01Z","content":"<USER_REQUEST>\nKeep <sample> and </USER_REQUEST> literal.\nSecond line\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nPrivate metadata with literal </USER_REQUEST>\n</ADDITIONAL_METADATA>\n<USER_SETTINGS_CHANGE>\nChanged \u0060Model Selection\u0060 from Auto to Gemini 3.5. Future responses use this model.\n</USER_SETTINGS_CHANGE>"}
{"step_index":3,"type":"PLANNER_RESPONSE","source":"MODEL","created_at":"2026-10-25T18:00:03Z","content":"Answer with <example>","thinking":"private reasoning","tool_calls":[{"name":"view_file","args":{"path":"notes.txt"}}]}
{"step_index":4,"type":"GENERIC","source":"MODEL","created_at":"2026-10-25T18:00:04Z","content":"  output with <USER_REQUEST>"}
{"step_index":5,"type":"GREP_SEARCH","created_at":"2026-10-25T18:00:05Z","content":"search results"}
{"step_index":6,"type":"PLANNER_RESPONSE","source":"MODEL","thinking":"more private reasoning"}
{"step_index":7,"type":"USER_INPUT","content":"<ADDITIONAL_METADATA>context only</ADDITIONAL_METADATA>"}
{"step_index":8,"type":"CHECKPOINT","source":"SYSTEM","content":"checkpoint"}
{"step_index":9,"type":"GENERIC","source":"MODEL","content":""}
`)
	var entries []entity.SessionEntry
	info, err := readTranscript(t.Context(), root, "transcript.jsonl", func(e entity.SessionEntry) bool {
		entries = append(entries, e)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Role: "user", Text: "Keep <sample> and </USER_REQUEST> literal.\nSecond line"},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "Answer with <example>"},
		{Kind: entity.SessionEntryToolCall, Role: "assistant", Text: `{"path":"notes.txt"}`, ToolName: "view_file"},
		{Kind: entity.SessionEntryToolResult, Role: "tool", Text: "  output with <USER_REQUEST>", ToolName: "view_file"},
		{Kind: entity.SessionEntryToolResult, Role: "tool", Text: "search results", ToolName: "grep_search"},
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries: %+v; want %d", len(entries), entries, len(want))
	}
	for i, entry := range entries {
		entry.Timestamp, entry.CallID = time.Time{}, ""
		if entry != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, entry, want[i])
		}
	}
	if entries[2].CallID == "" || entries[2].CallID != entries[3].CallID {
		t.Errorf("call and result must share an ID: %#v %+v", entries[2], entries[3])
	}
	if got := entries[0].Timestamp.Format(time.RFC3339); got != "2026-10-25T18:00:01Z" {
		t.Errorf("entry time = %s", got)
	}
	if info.Model != "Gemini 3.5" || info.StartedAt.Format(time.RFC3339) != "2026-10-25T18:00:00Z" ||
		info.ModifiedAt.Format(time.RFC3339) != "2026-10-25T18:00:05Z" || info.FileInfo == nil || info.FileInfo.Size() == 0 {
		t.Errorf("metadata = %+v", info)
	}
	if title, err := firstUserTitle(t.Context(), root, "transcript.jsonl"); err != nil || title != "Keep <sample> and </USER_REQUEST> literal." {
		t.Errorf("title = %q, err = %v", title, err)
	}
}

func TestCleanPromptKeepsLiteralMarkup(t *testing.T) {
	for in, want := range map[string]string{
		"<ADDITIONAL_METADATA>context</ADDITIONAL_METADATA>\nUse <example>literally</example>.":        "Use <example>literally</example>.",
		"<USER_SETTINGS_CHANGE>unclosed\nKeep this.":                                                   "<USER_SETTINGS_CHANGE>unclosed\nKeep this.",
		"Keep <ADDITIONAL_METADATA>literal</ADDITIONAL_METADATA>.":                                     "Keep <ADDITIONAL_METADATA>literal</ADDITIONAL_METADATA>.",
		"<USER_REQUEST>\nExplain <ADDITIONAL_METADATA>literal</ADDITIONAL_METADATA>.\n</USER_REQUEST>": "Explain <ADDITIONAL_METADATA>literal</ADDITIONAL_METADATA>.",
		"<USER_REQUEST>unclosed\nKeep this.":                                                           "<USER_REQUEST>unclosed\nKeep this.",
		"<USER_REQUEST>Hello</USER_REQUEST><USER_SETTINGS_CHANGE>private</USER_SETTINGS_CHANGE><ADDITIONAL_METADATA>first</ADDITIONAL_METADATA><ADDITIONAL_METADATA>second</ADDITIONAL_METADATA>": "Hello",
	} {
		if got := cleanPrompt(in); got != want {
			t.Errorf("cleanPrompt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranscriptMalformedFraming(t *testing.T) {
	const prompt = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"Preview"}`
	const answer = `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","model":"native-model","content":"Answer"}`
	for _, tc := range []struct {
		name, data string
		wantN      int
		wantModel  string
		wantErr    bool
	}{
		{name: "incomplete tail", data: prompt + "\n" + `{"step_index":1`, wantN: 1},
		{name: "complete unterminated", data: prompt + "\n" + answer, wantN: 2, wantModel: "native-model"},
		{name: "corrupt middle", data: prompt + "\n" + `{"step_index":1` + "\n" + answer, wantN: 1, wantErr: true},
		{name: "corrupt tail", data: prompt + "\n" + `{broken}`, wantN: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := transcriptFixture(t, tc.data)
			n := 0
			info, err := readTranscript(t.Context(), root, "transcript.jsonl", func(entity.SessionEntry) bool {
				n++
				return true
			})
			if n != tc.wantN || (err != nil) != tc.wantErr || info.Model != tc.wantModel {
				t.Fatalf("count = %d, model = %q, err = %v", n, info.Model, err)
			}
		})
	}
}

func TestFirstUserTitleBoundsPrefix(t *testing.T) {
	root := transcriptFixture(t, `{"step_index":0,"type":"SYSTEM_MESSAGE","source":"SYSTEM","content":"`+
		strings.Repeat("x", 256<<10)+`"}`+"\n"+`{"step_index":1,"type":"USER_INPUT","content":"Beyond prefix"}`)
	if title, err := firstUserTitle(t.Context(), root, "transcript.jsonl"); title != "" || err != nil {
		t.Fatalf("title = %q, err = %v", title, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := firstUserTitle(ctx, root, "transcript.jsonl"); err != context.Canceled {
		t.Fatalf("canceled title read: %v", err)
	}
}
