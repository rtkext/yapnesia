package codex_test

import (
	"strings"
	"testing"

	"yapnesia/internal/infrastructure/codex"
)

func TestRepositoryHidesOnlyConfirmedHousekeeping(t *testing.T) {
	const preamble = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions\n<INSTRUCTIONS>Rules</INSTRUCTIONS>\n<environment_context>cwd</environment_context>"}]}}` + "\n"
	const injected = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Workspace metadata without tags"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["environments.environment_context | source"]}}}` + "\n"
	const typed = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# Instructions\nExplain this heading"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["user.text | source"]}}}` + "\n"
	const user = `{"type":"event_msg","payload":{"type":"user_message","message":"No prompt"}}` + "\n"
	const assistant = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[]}}` + "\n"
	const tool = `{"type":"response_item","payload":{"type":"function_call_output","output":"ok"}}` + "\n"
	const meta = `{"type":"event_msg","payload":{"type":"token_count"}}` + "\n"
	const markup = `{"type":"event_msg","payload":{"type":"user_message","message":"<example>Explain this XML</example>"}}` + "\n"
	const attachment = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_image","image_url":"file:///diagram.png"}]}}` + "\n"

	for _, tc := range []struct {
		id      string
		body    string
		visible bool
	}{
		{id: "empty"},
		{id: "housekeeping", body: preamble + injected + meta},
		{id: "typed", body: typed, visible: true},
		{id: "one-request", body: user, visible: true},
		{id: "user-markup", body: markup, visible: true},
		{id: "assistant", body: assistant, visible: true},
		{id: "tool-only", body: tool, visible: true},
		{id: "attachment", body: attachment, visible: true},
		{id: "incomplete", body: `{"type":"response_item",`, visible: true},
		{id: "beyond-sample", body: strings.Repeat(meta, 5000) + user + strings.Repeat(meta, 6000), visible: true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			root := t.TempDir()
			if tc.id == "empty" {
				writeRollout(t, root, "session_index.jsonl", `{"id":"empty","thread_name":"A name is not activity"}`+"\n")
			}
			writeRollout(t, root, "sessions/rollout-fixture.jsonl", header(tc.id, "2026-12-02", "/repo")+tc.body)
			repo := codex.NewSessionRepository(root)
			rows, err := repo.List(t.Context())
			if err != nil || len(rows) > 1 || (len(rows) == 1) != tc.visible {
				t.Fatalf("list = %+v, %v; want visible=%v", rows, err, tc.visible)
			}
			if !tc.visible {
				if got, err := repo.Get(t.Context(), tc.id); err != nil || got.Metadata.Ref.ID != tc.id {
					t.Fatalf("hidden session no longer resolves by ID: %+v, %v", got, err)
				}
				writeRollout(t, root, "sessions/rollout-fixture.jsonl", header(tc.id, "2026-12-02", "/repo")+tc.body+user)
				if rows, err := repo.List(t.Context()); err != nil || len(rows) != 1 {
					t.Fatalf("session with a new request was not restored to the list: %+v, %v", rows, err)
				}
			}
		})
	}
}

func TestRepositoryKeepsServiceOnlyAncestorsOfVisibleSubagent(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-root.jsonl", header("root", "2026-12-02", "/repo"))
	writeRollout(t, home, "sessions/rollout-middle.jsonl", `{"type":"session_meta","payload":{"id":"middle","source":{"subagent":"review"},"parent_thread_id":"root"}}`+"\n")
	writeRollout(t, home, "sessions/rollout-child.jsonl", `{"type":"session_meta","payload":{"id":"child","source":{"subagent":"review"},"parent_thread_id":"middle"}}`+"\n"+conversation)
	rows, err := codex.NewSessionRepository(home).List(t.Context())
	if err != nil || len(rows) != 3 {
		t.Fatalf("list lost the parent chain: %+v, %v", rows, err)
	}
}
