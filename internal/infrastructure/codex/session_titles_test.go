package codex_test

import (
	"encoding/json"
	"strings"
	"testing"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/codex"
)

func TestRepositoryListsDescriptionsAndSubagentKinds(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "session_index.jsonl", `{"id":"named","thread_name":"Old name"}
{"id":"named","thread_name":"Fix pagination"}
{"id":"unsafe-name","thread_name":"Previous name"}
{"id":"unsafe-name","thread_name":"<unknown>Raw metadata</unknown>"}
`)
	const preamble = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /repo\nDo not use as a title"}]}}` + "\n"
	const prompt = `{"type":"event_msg","payload":{"type":"user_message","message":"  Trace   the\nload order  "}}` + "\n"
	const response = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Review the cache keys"}]}}` + "\n"
	const assistant = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"I checked the cache."}]}}` + "\n"
	const mixed = `{"type":"event_msg","payload":{"type":"user_message","message":"# AGENTS.md instructions for /repo\n<INSTRUCTIONS>Rules only</INSTRUCTIONS>\n<environment_context>Path metadata</environment_context>\n## My request: Fix mixed prompts"}}` + "\n"
	const wrapped = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>Path metadata</environment_context><app-context>Editor metadata</app-context><task>Review the branch</task>"}]}}` + "\n"
	const rules = `{"type":"event_msg","payload":{"type":"user_message","message":"# Instructions\nOnly rules, no request."}}` + "\n"
	const heading = `{"type":"event_msg","payload":{"type":"user_message","message":"# Rules page renders blank"}}` + "\n"
	const incomplete = `{"type":"event_msg","payload":{"type":"user_message","message":"<environment_context>Path metadata\n## My request: Still inside context"}}` + "\n"
	const tool = `{"type":"response_item","payload":{"type":"function_call","name":"read_file","arguments":"{}"}}` + "\n"
	const result = `{"type":"response_item","payload":{"type":"function_call_output","output":"ok"}}` + "\n"
	makeHeader := func(id, fields string) string {
		return `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/repo"` + fields + "}}\n"
	}
	cases := []struct {
		id       string
		extra    string
		content  string
		title    string
		subagent bool
		parent   string
	}{
		{id: "named", content: prompt, title: "Fix pagination"},
		{id: "unsafe-name", content: prompt, title: "Trace the load order"},
		{id: "embedded-request", content: assistant + mixed, title: "Fix mixed prompts"},
		{id: "wrapped-request", content: wrapped, title: "Review the branch"},
		{id: "instructions-with-result", content: rules + result},
		{id: "ordinary-heading", content: heading, title: "Rules page renders blank"},
		{id: "tool-only", content: incomplete + rules + tool, title: "read_file"},
		{id: "assistant-before-tool-fallback", content: tool + assistant, title: "I checked the cache."},
		{id: "prompt", extra: `,"source":"cli"`, content: preamble + prompt, title: "Trace the load order"},
		{id: "spawned", extra: `,"session_id":"prompt","source":{"subagent":{"thread_spawn":{"parent_thread_id":"prompt"}}},"parent_thread_id":"other"`, content: response, title: "Review the cache keys", subagent: true, parent: "prompt"},
		{id: "review", extra: `,"source":{"subagent":"review"}`, content: response, title: "Review the cache keys", subagent: true},
		{id: "guardian", extra: `,"source":{"subagent":{"other":"guardian"}},"parent_thread_id":"prompt"`, content: assistant, title: "I checked the cache.", subagent: true, parent: "prompt"},
		{id: "thread-source", extra: `,"thread_source":"subagent","parent_thread_id":"prompt"`, content: result, subagent: true, parent: "prompt"},
		{id: "malformed-parent", extra: `,"source":{"subagent":{"thread_spawn":{"parent_thread_id":false}}},"parent_thread_id":123`, content: result, subagent: true},
		{id: "fork", extra: `,"source":"cli","forked_from_id":"prompt","parent_thread_id":"prompt"`, content: assistant, title: "I checked the cache."},
		{id: "future-thread-source", extra: `,"thread_source":{"unexpected":"shape"}`, content: prompt, title: "Trace the load order"},
		{id: "result-without-title", content: result},
	}
	for _, tc := range cases {
		writeRollout(t, home, "sessions/rollout-"+tc.id+".jsonl", makeHeader(tc.id, tc.extra)+tc.content)
	}
	repo := codex.NewSessionRepository(home)
	rows, err := repo.List(t.Context())
	if err != nil || len(rows) != len(cases) {
		t.Fatalf("list has %d sessions: %v", len(rows), err)
	}
	byID := make(map[string]entity.SessionMetadata, len(rows))
	for _, row := range rows {
		byID[row.Ref.ID] = row
	}
	for _, tc := range cases {
		got := byID[tc.id]
		if got.Ref.ID != tc.id || got.Title != tc.title || got.IsSubagent != tc.subagent {
			t.Errorf("%s: title %q, subagent %v; want %q, %v", tc.id, got.Title, got.IsSubagent, tc.title, tc.subagent)
		}
		var wantParent entity.SessionRef
		if tc.parent != "" {
			wantParent = entity.SessionRef{Source: entity.SessionSourceCodex, ID: tc.parent}
		}
		if got.ParentRef != wantParent {
			t.Errorf("%s: parent = %+v, want %+v", tc.id, got.ParentRef, wantParent)
		}
	}
	got, err := repo.Get(t.Context(), "spawned")
	if err != nil || !got.Metadata.IsSubagent || got.Metadata.ParentRef != byID["spawned"].ParentRef {
		t.Fatalf("inspected subagent = %+v, %v", got.Metadata, err)
	}
}

func TestRepositoryTitleSamplingDoesNotDropLargeHeadersOrReadLatePrompts(t *testing.T) {
	home := t.TempDir()
	pad, err := json.Marshal(strings.Repeat("x", 320<<10))
	if err != nil {
		t.Fatal(err)
	}
	const late = `{"type":"event_msg","payload":{"type":"user_message","message":"Beyond title budget"}}` + "\n"
	writeRollout(t, home, "sessions/rollout-late.jsonl",
		header("late", "2026-12-02", "/repo")+`{"type":"meta","payload":`+string(pad)+"}\n"+late)
	writeRollout(t, home, "sessions/rollout-big-header.jsonl",
		`{"type":"session_meta","payload":{"id":"big-header","cwd":"/repo","extra":`+string(pad)+"}}\n"+late)
	rows, err := codex.NewSessionRepository(home).List(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatalf("list has %d sessions: %v", len(rows), err)
	}
	for _, row := range rows {
		if row.Title != "" {
			t.Errorf("%s: unexpectedly read late prompt %q", row.Ref.ID, row.Title)
		}
	}
}
