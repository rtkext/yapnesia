package sessionfiles_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func TestReadLinesBoundsRecordsAndAllowsEarlyStop(t *testing.T) {
	dir := t.TempDir()
	data := "header\n" + strings.Repeat("x", 16<<20+1) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	var header string
	_, err = sessionfiles.ReadLines(t.Context(), root, "rollout", func(line []byte, terminated bool) (bool, error) {
		if terminated {
			header = string(line)
		}
		return false, nil
	})
	if err != nil || header != "header" {
		t.Fatalf("early stop = %q, %v", header, err)
	}
	_, err = sessionfiles.ReadLines(t.Context(), root, "rollout", func([]byte, bool) (bool, error) { return true, nil })
	if !errors.Is(err, sessionfiles.ErrLineTooLong) {
		t.Fatalf("expected size limit on the next line, got %v", err)
	}
}

func TestReadLinesRejectsSymlinkInsideRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other-file"), []byte("not the rollout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other-file", filepath.Join(dir, "rollout")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	_, err = sessionfiles.ReadLines(t.Context(), root, "rollout", func([]byte, bool) (bool, error) {
		t.Error("visitor received a symlink target")
		return false, nil
	})
	if err == nil {
		t.Fatal("read accepted a symlink")
	}
}

func TestReadLinesPreservesFraming(t *testing.T) {
	longLine := strings.Repeat("abc", 4000)
	root, _ := fixtureRoot(t, "\n"+longLine+"\ntail")
	type record struct {
		text       string
		terminated bool
	}
	var got []record
	_, err := sessionfiles.ReadLines(t.Context(), root, "rollout", func(line []byte, terminated bool) (bool, error) {
		got = append(got, record{string(line), terminated})
		return true, nil
	})
	want := []record{{"", true}, {longLine, true}, {"tail", false}}
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("read %d records, want %d", len(got), len(want))
	}
	for i, entry := range got {
		if entry != want[i] {
			t.Errorf("record %d: size=%d terminated=%v; want size=%d terminated=%v", i, len(entry.text), entry.terminated, len(want[i].text), want[i].terminated)
		}
	}
}

func TestReadLinesDoesNotFollowAppends(t *testing.T) {
	root, path := fixtureRoot(t, "before\n")
	var lines []string
	_, err := sessionfiles.ReadLines(t.Context(), root, "rollout", func(line []byte, _ bool) (bool, error) {
		lines = append(lines, string(line))
		if len(lines) == 1 {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return false, err
			}
			_, err = f.WriteString("after\n")
			return true, errors.Join(err, f.Close())
		}
		return true, nil
	})
	if err != nil || len(lines) != 1 || lines[0] != "before" {
		t.Fatalf("read while appending = %q, %v", lines, err)
	}

	lines = nil
	_, err = sessionfiles.ReadLines(t.Context(), root, "rollout", func(line []byte, _ bool) (bool, error) {
		lines = append(lines, string(line))
		return true, nil
	})
	if err != nil || len(lines) != 2 || lines[0] != "before" || lines[1] != "after" {
		t.Fatalf("read after reopening = %q, %v", lines, err)
	}
}

func fixtureRoot(t testing.TB, data string) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, path
}

func BenchmarkReadLines(b *testing.B) {
	for _, workload := range []struct {
		name      string
		lineBytes int
		firstOnly bool
	}{
		{"header_from_8MiB", 512, true},
		{"stream_512B_lines", 512, false},
		{"stream_128KiB_lines", 128 << 10, false},
	} {
		b.Run(workload.name, func(b *testing.B) {
			const size = 8 << 20
			lines := size / workload.lineBytes
			root, _ := fixtureRoot(b, strings.Repeat(strings.Repeat("x", workload.lineBytes-1)+"\n", lines))
			if workload.firstOnly {
				lines = 1
			} else {
				b.SetBytes(size)
			}
			b.ReportAllocs()
			for b.Loop() {
				got := 0
				_, err := sessionfiles.ReadLines(b.Context(), root, "rollout", func([]byte, bool) (bool, error) {
					got++
					return !workload.firstOnly, nil
				})
				if err != nil || got != lines {
					b.Fatalf("read %d records, want %d: %v", got, lines, err)
				}
			}
		})
	}
}

func TestReadPrefixLinesKeepsPhysicalSizeAndReportsCutRecord(t *testing.T) {
	root, _ := fixtureRoot(t, "head\nsecond\ntail\n")
	for _, tc := range []struct {
		budget int64
		want   string
	}{
		{budget: 0, want: ""},
		{budget: 8, want: "head|sec/"},
	} {
		var got strings.Builder
		info, err := sessionfiles.ReadPrefixLines(t.Context(), root, "rollout", tc.budget,
			func(line []byte, terminated bool) (bool, error) {
				got.Write(line)
				if terminated {
					got.WriteByte('|')
				} else {
					got.WriteByte('/')
				}
				return true, nil
			})
		if err != nil || info.Size() != 17 || got.String() != tc.want {
			t.Fatalf("read prefix %d bytes: got %q and stat %v, %v; want %q and size 17", tc.budget, got.String(), info, err, tc.want)
		}
	}
}

func TestReadEdgeLinesSkipsClippedRecordAndDoesNotFollowAppends(t *testing.T) {
	const before = "head\nlong entry\nfirst\nlast\n"
	for _, budget := range []int64{int64(len("first\nlast\n")), int64(len("entry\nfirst\nlast\n"))} {
		root, path := fixtureRoot(t, before)
		var tail strings.Builder
		info, err := sessionfiles.ReadEdgeLines(t.Context(), root, "rollout", 8, budget,
			func([]byte, bool) (bool, error) {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					return false, err
				}
				_, err = f.WriteString("appended\n")
				return false, errors.Join(err, f.Close())
			}, func(line []byte, _ bool) (bool, error) {
				tail.Write(line)
				tail.WriteByte('\n')
				return true, nil
			})
		if err != nil || info.Size() != int64(len(before)) || tail.String() != "first\nlast\n" {
			t.Fatalf("tail budget %d: tail=%q, stat=%v, err=%v", budget, tail.String(), info, err)
		}
	}
}
