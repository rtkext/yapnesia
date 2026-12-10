package opencode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func writeLegacyRecord(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyTranscriptAndCatalog(t *testing.T) {
	ctx := t.Context()
	history := legacyHistory{path: t.TempDir()}
	for name, data := range map[string]string{
		"session/proj/ses_parent.json": `{"id":"ses_parent","projectID":"proj","directory":"/work","title":"Parent", "time":{"created":1800000000000,"updated":1800000000000}}`,
		"session/proj/ses_child.json":  `{"id":"ses_child","parentID":"ses_parent","projectID":"proj","directory":"/work","time":{"created":1800000001000,"updated":1800000005000}}`,
		"session/proj/ses_shell.json":  `{"id":"ses_shell","projectID":"proj","directory":"/work","title":"Shell","time":{"created":1800000006000,"updated":1800000009000}}`,
		"message/ses_child/msg_z.json": `{"id":"msg_z","sessionID":"ses_child","role":"user","time":{"created":1800000002000},"model":{"providerID":"dev","modelID":"other"}}`,
		"message/ses_child/msg_a.json": `{"id":"msg_a","sessionID":"ses_child","role":"assistant","time":{"created":1800000003000,"completed":1800000004000},"providerID":"dev","modelID":"demo"}`,
		"message/ses_shell/msg_s.json": `{"id":"msg_s","sessionID":"ses_shell","role":"user","time":{"created":1800000007000}}`,
		"part/msg_z/prt_1.json":        `{"id":"prt_1","sessionID":"ses_child","messageID":"msg_z","type":"text","synthetic":true,"text":"private reminder"}`,
		"part/msg_z/prt_2.json": `{
  "id": "prt_2", "sessionID": "ses_child", "messageID": "msg_z", "type": "text",
  "text": "<system-reminder>internal</system-reminder>\n\nlook <example>here</example>"
}`,
		"part/msg_a/prt_1.json": `{"id":"prt_1","sessionID":"ses_child","messageID":"msg_a","type":"tool","callID":"call_example","tool":"read","state":{"status":"completed","input":{"path":"notes"},"output":"returned here"}}`,
		"part/msg_a/prt_2.json": `{"id":"prt_2","sessionID":"ses_child","messageID":"msg_a","type":"text","text":"assistant answer"}`,
		"part/msg_s/prt_1.json": `{"id":"prt_1","sessionID":"ses_shell","messageID":"msg_s","type":"text","ignored":true,"text":"not a prompt"}`,
		"part/msg_s/prt_2.json": `{"id":"prt_2","sessionID":"ses_shell","messageID":"msg_wrong","type":"text","text":"wrong owner"}`,
		"part/msg_s/prt_3.json": `{"id":"prt_3","sessionID":"ses_shell","messageID":"msg_s","type":"text","text":"incomplete`,
	} {
		writeLegacyRecord(t, history.path, name, data)
	}

	all, err := history.list(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("list = %+v, %v; want visible child and parent only", all, err)
	}
	child := all[0]
	if child.Ref != (entity.SessionRef{ID: "ses_child", Source: entity.SessionSourceOpenCode}) || child.ParentRef != all[1].Ref ||
		!child.IsSubagent || child.CWD != "/work" || child.Title != "look <example>here</example>" || child.Model != "dev/demo" || all[1].Title != "Parent" {
		t.Fatalf("list metadata = %+v", all)
	}

	got, err := history.refresh(ctx, child.Ref.ID, "")
	if err != nil || got == nil || got.Revision == "" || len(got.Entries) != 4 {
		t.Fatalf("refresh = %+v, %v", got, err)
	}
	want := []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Role: "user", Text: "look <example>here</example>", Timestamp: time.UnixMilli(1800000002000)},
		{Kind: entity.SessionEntryToolCall, Role: "assistant", CallID: "call_example", ToolName: "read", Text: `{"path":"notes"}`, Timestamp: time.UnixMilli(1800000003000)},
		{Kind: entity.SessionEntryToolResult, Role: "tool", CallID: "call_example", Text: "returned here", Timestamp: time.UnixMilli(1800000003000)},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "assistant answer", Timestamp: time.UnixMilli(1800000003000)},
	}
	if !slices.Equal(got.Entries, want) || got.Metadata.Title != child.Title || got.Metadata.Model != child.Model {
		t.Fatalf("inspection = %+v, want entries %+v", got, want)
	}
	if unchanged, err := history.refresh(ctx, child.Ref.ID, got.Revision); unchanged != nil || err != nil {
		t.Fatalf("unchanged refresh = %+v, %v", unchanged, err)
	}
	match := func(needle string) []string {
		t.Helper()
		hits, err := history.matchTranscripts(ctx, []string{child.Ref.ID, "ses_shell"}, func(entry entity.SessionEntry) bool {
			return strings.Contains(entry.Text, needle)
		})
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	if hits := match("returned here"); !slices.Equal(hits, []string{"ses_child"}) {
		t.Fatalf("tool result search = %v", hits)
	}
	if hits := match("reminder"); len(hits) != 0 {
		t.Fatalf("hidden context was searchable: %v", hits)
	}
	if got := history.lastPromptAt(ctx); !got.Equal(time.UnixMilli(1800000002000)) {
		t.Fatalf("last prompt = %v; assistant or ignored user activity must not count", got)
	}

	part := filepath.Join(history.path, "part/msg_a/prt_2.json")
	old, err := os.Stat(part)
	if err != nil {
		t.Fatal(err)
	}
	writeLegacyRecord(t, history.path, "part/msg_a/prt_2.json", `{"id":"prt_2","sessionID":"ses_child","messageID":"msg_a","type":"text","text":"corrected answer"}`)
	if err := os.Chtimes(part, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	changed, err := history.refresh(ctx, child.Ref.ID, got.Revision)
	if err != nil || changed == nil || changed.Revision == got.Revision || len(changed.Entries) != 4 || changed.Entries[3].Text != "corrected answer" {
		t.Fatalf("same-size, same-mtime edit was lost: %+v, %v", changed, err)
	}
}

func TestLegacyUsagePrefersStepsAndIgnoresForkCopies(t *testing.T) {
	ctx := t.Context()
	history := legacyHistory{path: t.TempDir()}
	for name, data := range map[string]string{
		"session/proj/ses_steps.json":             `{"id":"ses_steps","projectID":"proj","directory":"/steps","time":{"created":1800000000000,"updated":1800000010000}}`,
		"session/proj/ses_fallback.json":          `{"id":"ses_fallback","projectID":"proj","directory":"/fallback","time":{"created":1800000000000,"updated":1800000010000}}`,
		"session/proj/ses_pending.json":           `{"id":"ses_pending","projectID":"proj","directory":"/pending","time":{"created":1800000009000,"updated":1800000010000}}`,
		"message/ses_steps/msg_multi.json":        `{"id":"msg_multi","sessionID":"ses_steps","role":"assistant","providerID":"p","modelID":"a","time":{"created":1800000001000,"completed":1800000005000},"tokens":{"input":999}}`,
		"message/ses_fallback/msg_zero.json":      `{"id":"msg_zero","sessionID":"ses_fallback","role":"assistant","providerID":"p","modelID":"a","time":{"created":1800000001000,"completed":1800000005000},"tokens":{"input":0,"output":0,"cache":{"read":7,"write":0}}}`,
		"message/ses_pending/msg_copy.json":       `{"id":"msg_copy","sessionID":"ses_pending","role":"assistant","providerID":"p","modelID":"a","time":{"created":1800000001000,"completed":1800000005000},"tokens":{"input":500}}`,
		"message/ses_pending/msg_wait.json":       `{"id":"msg_wait","sessionID":"ses_pending","role":"assistant","providerID":"p","modelID":"a","time":{"created":1800000009000},"tokens":{"input":666}}`,
		"message/ses_pending/msg_old_prompt.json": `{"id":"msg_old_prompt","sessionID":"ses_pending","role":"user","time":{"created":1800000008000}}`,
		"part/msg_old_prompt/prt_1.json":          `{"id":"prt_1","sessionID":"ses_pending","messageID":"msg_old_prompt","type":"text","text":"copied from a deleted original session"}`,
		"part/msg_multi/prt_1.json":               `{"id":"prt_1","sessionID":"ses_steps","messageID":"msg_multi","type":"text","text":"working"}`,
		"part/msg_multi/prt_2.json":               `{"id":"prt_2","sessionID":"ses_steps","messageID":"msg_multi","type":"step-finish","tokens":{"input":10,"output":2,"cache":{"read":100,"write":3}}}`,
		"part/msg_multi/prt_3.json":               `{"id":"prt_3","sessionID":"ses_steps","messageID":"msg_multi","type":"step-finish","tokens":{"input":5,"output":1,"cache":{"read":10,"write":0}}}`,
		"part/msg_zero/prt_1.json":                `{"id":"prt_1","sessionID":"ses_fallback","messageID":"msg_zero","type":"text","text":"cached"}`,
		"part/msg_copy/prt_1.json":                `{"id":"prt_1","sessionID":"ses_pending","messageID":"msg_copy","type":"text","text":"copy"}`,
	} {
		writeLegacyRecord(t, history.path, name, data)
	}
	start, end := time.UnixMilli(1800000000000), time.UnixMilli(1800003600000)
	totals, err := history.readTokenUsage(ctx, start, end)
	steps := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: "/steps", Model: "p/a"}
	fallback := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: "/fallback", Model: "p/a"}
	if err != nil || len(totals) != 2 || totals[steps] != (entity.TokenUsage{Total: 131, CacheableInput: 128, CachedInput: 110}) ||
		totals[fallback] != (entity.TokenUsage{Total: 7, CacheableInput: 7, CachedInput: 7}) {
		t.Fatalf("history totals = %+v, %v", totals, err)
	}
	recent, err := history.recentSessionUsage(ctx, start, end)
	if err != nil || len(recent) != 3 {
		t.Fatalf("recent = %+v, %v", recent, err)
	}
	byID := make(map[string]*float64)
	for _, row := range recent {
		byID[row.Session.Ref.ID] = row.TokensPerHour
	}
	if steps := byID["ses_steps"]; steps == nil || *steps != 21 {
		t.Fatalf("step rate = %v; want 21 fresh tokens per hour", steps)
	}
	if zero := byID["ses_fallback"]; zero == nil || *zero != 0 {
		t.Fatalf("cache-only rate = %v; want measured zero", zero)
	}
	if pending, ok := byID["ses_pending"]; !ok || pending != nil {
		t.Fatalf("pending session rate = %v, present=%t; want unknown", pending, ok)
	}
	if got := history.lastPromptAt(ctx); !got.IsZero() {
		t.Fatalf("a copied prompt is not local activity: %v", got)
	}
}

func TestLegacyReadsStayInStorageAndHonorCancellation(t *testing.T) {
	history := legacyHistory{path: t.TempDir()}
	outside := t.TempDir()
	writeLegacyRecord(t, history.path, "session/proj/ses_safe.json", `{"id":"ses_safe","projectID":"proj"}`)
	writeLegacyRecord(t, history.path, "message/ses_safe/msg_1.json", `{"id":"msg_1","sessionID":"ses_safe","role":"user","time":{"created":1800000001000}}`)
	writeLegacyRecord(t, outside, "prt_1.json", `{"id":"prt_1","sessionID":"ses_safe","messageID":"msg_1","type":"text","text":"external"}`)
	if err := os.MkdirAll(filepath.Join(history.path, "part/msg_1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "prt_1.json"), filepath.Join(history.path, "part/msg_1/prt_1.json")); err != nil {
		t.Fatal(err)
	}
	const oversized = "part/msg_1/prt_2.json"
	writeLegacyRecord(t, history.path, oversized, `{"id":"prt_2","sessionID":"ses_safe","messageID":"msg_1","type":"text","text":"oversized"}`)
	file, err := os.OpenFile(filepath.Join(history.path, oversized), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(strings.Repeat(" ", 17<<20)); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	view, err := history.refresh(t.Context(), "ses_safe", "")
	if err != nil || view == nil || len(view.Entries) != 0 {
		t.Fatalf("unsafe or unbounded read returned entries: %+v, %v", view, err)
	}
	if _, err := history.refresh(t.Context(), "../ses_safe", ""); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("path-like session ID: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := history.list(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list: %v", err)
	}
}

func TestLegacySkipsSymlinkedStorageNamespace(t *testing.T) {
	history := legacyHistory{path: t.TempDir()}
	outside := t.TempDir()
	writeLegacyRecord(t, history.path, "session/proj/ses_safe.json", `{"id":"ses_safe","projectID":"proj"}`)
	writeLegacyRecord(t, outside, "ses_safe/msg_1.json", `{"id":"msg_1","sessionID":"ses_safe","role":"user","time":{"created":1800000001000}}`)
	writeLegacyRecord(t, history.path, "part/msg_1/prt_1.json", `{"id":"prt_1","sessionID":"ses_safe","messageID":"msg_1","type":"text","text":"outside owner"}`)
	if err := os.Symlink(outside, filepath.Join(history.path, "message")); err != nil {
		t.Fatal(err)
	}
	view, err := history.refresh(t.Context(), "ses_safe", "")
	if err != nil || view == nil || len(view.Entries) != 0 {
		t.Fatalf("symlinked namespace was not skipped: %+v, %v", view, err)
	}
}

func TestLegacyRejectsSymlinkedStorageRoot(t *testing.T) {
	outside := t.TempDir()
	writeLegacyRecord(t, outside, "session/proj/ses_old.json", `{"id":"ses_old","projectID":"proj"}`)
	writeLegacyRecord(t, outside, "message/ses_old/msg_old.json", `{"id":"msg_old","sessionID":"ses_old","role":"user","time":{"created":110}}`)
	writeLegacyRecord(t, outside, "part/msg_old/prt_old.json", `{"id":"prt_old","messageID":"msg_old","sessionID":"ses_old","type":"text","text":"Outside store"}`)
	parent := t.TempDir()
	history := legacyHistory{path: filepath.Join(parent, "storage")}
	if err := os.Symlink(outside, history.path); err != nil {
		t.Fatal(err)
	}
	if rows, err := history.list(t.Context()); len(rows) != 0 || err == nil {
		t.Fatalf("symlinked storage root should be rejected: %+v, %v", rows, err)
	}
}
