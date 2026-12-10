package codex_test

import (
	"encoding/json"
	"testing"

	"yapnesia/internal/infrastructure/codex"
)

func TestLegacyCodexInspectionNormalizesPreambleWithoutStrippingQuotedText(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"standalone", "# AGENTS.md instructions\n\n<INSTRUCTIONS>rules</INSTRUCTIONS>\n<environment_context>workspace</environment_context>", ""},
		{"bundled", "# AGENTS.md instructions for /repo\n<INSTRUCTIONS>rules</INSTRUCTIONS>\n<environment_context>setup</environment_context>\n\nFix the login bug", "Fix the login bug"},
		{"user-context", "<user_instructions>setup</user_instructions>\nContinue", "Continue"},
		{"embedded-literal", "Explain <environment_context>example</environment_context>", "Explain <environment_context>example</environment_context>"},
		{"ordinary-heading", "# AGENTS.md instructions\nReview this document", "# AGENTS.md instructions\nReview this document"},
		{"unclosed", "<environment_context>quoted example", "<environment_context>quoted example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			body, err := json.Marshal(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			record := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":` + string(body) + `}]}}` + "\n"
			writeRollout(t, home, "sessions/rollout-test.jsonl", header("test", "2026-12-01", "/repo")+record)
			inspection, err := codex.NewSessionRepository(home).Get(t.Context(), "test")
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(inspection.Entries) != 0 {
					t.Fatalf("service prompt leaked: %+v", inspection.Entries)
				}
				return
			}
			if len(inspection.Entries) != 1 || inspection.Entries[0].Text != tc.want {
				t.Fatalf("got %+v, want %q", inspection.Entries, tc.want)
			}
		})
	}
}

func TestCodexInspectionKeepsTypedUserTextBesideNonTextParts(t *testing.T) {
	home := t.TempDir()
	const record = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_image","data":{"format":"png"}},{"type":"input_text","text":"<environment_context>quoted user text</environment_context>"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["user.image","user.text"]}}}` + "\n"
	writeRollout(t, home, "sessions/rollout-test.jsonl", header("test", "2026-12-01", "/repo")+record)
	inspection, err := codex.NewSessionRepository(home).Get(t.Context(), "test")
	if err != nil || len(inspection.Entries) != 1 || inspection.Entries[0].Text != "<environment_context>quoted user text</environment_context>" {
		t.Fatalf("entries=%+v err=%v", inspection.Entries, err)
	}
}
