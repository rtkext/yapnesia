package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvCommandsKeepAliasesAndOutputPaths(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		command string
		file    string
		want    string
	}{
		{command: "docs-env", want: "LOG_LEVEL"},
		{command: "gen-env", file: "example.env", want: "LOG_LEVEL=info"},
		{command: "docs-env-md", file: "variables.md", want: "| `LOG_LEVEL` |"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			cmd := newCommand()
			var out bytes.Buffer
			cmd.Writer = &out
			args := []string{"ass", tc.command}
			path := filepath.Join(dir, tc.file)
			if tc.file != "" {
				args = append(args, "-o", path)
			}
			if err := cmd.Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if tc.file != "" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				got = string(data)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("missing %q in %q", tc.want, got)
			}
		})
	}
}
