package indexfeed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"
)

func TestFilePageResumesAcrossMissingCandidatesAndDirectories(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{
		"active/02/second.jsonl", "active/02/first.jsonl", "active/01/old.jsonl",
		"archive/archived.jsonl",
	} {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "archive"), filepath.Join(dir, "active", "99")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dirs := []string{"active", "archive"}
	seen := 0
	match := func(path string) bool {
		if strings.HasSuffix(path, ".jsonl") {
			seen++
			return true
		}
		return false
	}
	first, more, err := FilePage(t.Context(), root, dirs, "", 1, match)
	if err != nil || !more || seen != 1 || !slices.Equal(first, []string{"active/02/second.jsonl"}) {
		t.Fatalf("first page = %v, more=%t, seen=%d, %v", first, more, seen, err)
	}
	if err := root.Remove(first[0]); err != nil {
		t.Fatal(err)
	}
	next, more, err := FilePage(t.Context(), root, dirs, first[0], 4, match)
	want := []string{"active/02/first.jsonl", "active/01/old.jsonl", "archive/archived.jsonl"}
	if err != nil || more || !slices.Equal(next, want) {
		t.Fatalf("resumed page = %v, more=%t, %v; want %v", next, more, err, want)
	}
	if _, _, err := FilePage(t.Context(), root, dirs, "unrelated/file.jsonl", 1, match); err == nil {
		t.Fatal("accepted a cursor outside the selected directories")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := FilePage(ctx, root, dirs, "", 1, match); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled page returned %v", err)
	}
}

func TestIndexCursorCanOnlyResumeItsSourceAndProjection(t *testing.T) {
	type checkpoint struct{ After string }
	dir := t.TempDir()
	source := entity.SessionSource("synthetic")
	scope := Scope(source, dir)
	if scope != Scope(source, dir+string(os.PathSeparator)+".") || scope == Scope(source, filepath.Join(dir, "other")) ||
		scope.Source != source || scope.StoreID == "" || strings.Contains(scope.StoreID, dir) {
		t.Fatalf("scope does not identify a store opaquely: %+v", scope)
	}
	want := checkpoint{After: "the last session"}
	pos, err := EncodeCursor(scope, entity.SessionIndexCatalog, want)
	if err != nil || pos == "" {
		t.Fatalf("encode cursor: %q, %v", pos, err)
	}
	got, err := DecodeCursor[checkpoint](pos, scope, entity.SessionIndexCatalog)
	if err != nil || got != want {
		t.Fatalf("resume cursor = %+v, %v; want %+v", got, err, want)
	}
	if _, err := DecodeCursor[checkpoint](pos, scope, entity.SessionIndexTranscript); err == nil {
		t.Fatal("a different projection accepted the cursor")
	}
	if _, err := DecodeCursor[checkpoint](pos, Scope(source, filepath.Join(dir, "other")), entity.SessionIndexCatalog); err == nil {
		t.Fatal("a different store accepted the cursor")
	}
}
