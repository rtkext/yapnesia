package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestSavedProviderPathsTakeEffectOnlyInNewApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("OPENCODE_DB", filepath.Join(home, "opencode.db"))
	t.Setenv("KIMI_CODE_HOME", filepath.Join(home, "kimi"))
	oldStore, newStore := filepath.Join(home, "old Codex"), filepath.Join(home, "new Codex")
	t.Setenv("CODEX_HOME", oldStore)
	const oldID = "01841f2e-7ea5-7cff-a126-d75f8c99bbfb"
	const newID = "01841f2e-7ea5-7cff-a126-d75f8c99bbfc"
	for path, id := range map[string]string{oldStore: oldID, newStore: newID} {
		folder := filepath.Join(path, "sessions")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		rollout := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q}}\n", id, home) +
			`{"type":"event_msg","payload":{"type":"user_message","message":"Test provider settings"}}` + "\n"
		if err := os.WriteFile(filepath.Join(folder, "rollout-"+id+".jsonl"), []byte(rollout), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(home, "custom codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	source := entity.SessionSourceCodex
	type appState struct {
		fx.In
		Index    *usecases.SessionIndexUseCase
		Resume   usecases.ResumeUseCase
		Settings *usecases.ProviderSettingsUseCase
	}
	start := func() appState {
		t.Helper()
		var state appState
		app := NewApp(fx.NopLogger, fx.Invoke(func(s appState) { state = s }))
		if err := app.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Stop(context.WithoutCancel(ctx)) })
		return state
	}
	sync := func(app appState) {
		t.Helper()
		for count := 0; count < 64; count++ {
			state, err := app.Index.Step(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !state.More {
				return
			}
		}
		t.Fatal("index pass did not finish")
	}
	read := func(app appState) []entity.SessionMetadata {
		t.Helper()
		rows, err := app.Index.Catalog(ctx, []entity.SessionSource{source}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	old := start()
	sync(old)
	paths := entity.ProviderPaths{Binary: binary, SessionsPath: newStore}
	if _, err := old.Settings.Save(ctx, source, paths); err != nil {
		t.Fatal(err)
	}
	if loaded, err := old.Settings.Load(ctx); err != nil || loaded[source] != paths || old.Settings.Startup().Paths[source] == paths {
		t.Fatalf("saved settings = %v, %v; active = %v", loaded, err, old.Settings.Startup())
	}
	if rows := read(old); len(rows) != 1 || rows[0].Ref.ID != oldID {
		t.Fatalf("running app lost existing scope: %v", rows)
	}
	restarted := start()
	if rows := read(restarted); len(rows) != 0 {
		t.Fatalf("new scope leaked old catalog rows: %v", rows)
	}
	sync(restarted)
	rows := read(restarted)
	if len(rows) != 1 || rows[0].Ref.ID != newID {
		t.Fatalf("restart did not use configured history: %v", rows)
	}
	command, err := restarted.Resume.Execute(rows[0])
	if err != nil || command.Executable != binary || !slices.Equal(command.Env, []string{"CODEX_HOME=" + newStore}) {
		t.Fatalf("native resume does not target configured binary and history: %+v, %v", command, err)
	}
}
