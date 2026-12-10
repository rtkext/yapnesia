package sessionindex_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

func TestBekkoSemanticIndex(t *testing.T) {
	modelDir := os.Getenv("BEKKO_MODEL_DIR")
	if modelDir == "" {
		t.Skip("set BEKKO_MODEL_DIR to run the real-model integration experiment")
	}
	if !filepath.IsAbs(modelDir) {
		t.Fatal("BEKKO_MODEL_DIR must be an absolute path")
	}
	python := os.Getenv("BEKKO_PYTHON")
	if python == "" {
		python = "python3"
	}

	var fixture struct {
		Sessions []struct {
			Store, ID string
			Entries   []entity.SessionEntry
		}
		Queries json.RawMessage
	}
	raw, err := os.ReadFile("testdata/bekko_history.json")
	must(t, err)
	must(t, json.Unmarshal(raw, &fixture))

	r := openIndex(t, indexPath(t))
	ctx := t.Context()
	type message struct {
		Source, Store, Session, Revision, Role, Text string
		Ordinal                                      int
	}
	payload := struct {
		Messages []message
		Queries  json.RawMessage
	}{Queries: fixture.Queries}
	for _, session := range fixture.Sessions {
		scope := entity.SessionIndexScope{Source: primary.Source, StoreID: session.Store}
		sessionRef := ref(session.ID)
		must(t, r.ApplyCatalogBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
			Upserts: []entity.IndexedSession{catalog(session.ID, "catalog-r1", at, at)},
		}))
		must(t, r.ApplyTranscriptBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTranscript]{
			Upserts: []entity.IndexedTranscript{{Ref: sessionRef, Revision: "transcript-r1", Entries: session.Entries}},
		}))
		snapshot, err := r.ReadInspection(ctx, scope, sessionRef)
		must(t, err)
		if snapshot == nil || snapshot.Revision != "transcript-r1" || snapshot.Metadata.Ref != sessionRef {
			t.Fatalf("failed to read the indexed transcript %s/%s", scope.StoreID, session.ID)
		}
		for ordinal, entry := range snapshot.Entries {
			if text, visible := transcript.MessageText(entry); visible {
				payload.Messages = append(payload.Messages, message{
					Source:   string(scope.Source),
					Store:    scope.StoreID,
					Session:  session.ID,
					Revision: snapshot.Revision,
					Role:     entry.Role,
					Text:     text,
					Ordinal:  ordinal,
				})
			}
		}
	}
	input, err := json.Marshal(payload)
	must(t, err)

	for _, dim := range []int{64, 128} {
		t.Run(strconv.Itoa(dim), func(t *testing.T) {
			probe := filepath.Join("..", "..", "..", "scripts", "test_bekko.py")
			cmd := exec.CommandContext(t.Context(), python, "-I", probe, modelDir, strconv.Itoa(dim), filepath.Join(t.TempDir(), "vectors.sqlite"))
			cmd.Env = append(os.Environ(), "TOKENIZERS_PARALLELISM=false", "OPENBLAS_NUM_THREADS=1")
			cmd.Stdin = bytes.NewReader(input)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("Bekko INT8 %dd experiment: %v\n%s", dim, err, output)
			}
			t.Logf("%s", output)
		})
	}
}
