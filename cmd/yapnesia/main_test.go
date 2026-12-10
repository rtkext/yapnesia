package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

func TestHelpUsesYapnesiaName(t *testing.T) {
	cmd := newCommand()
	var out bytes.Buffer
	cmd.Writer = &out
	if err := cmd.Run(t.Context(), []string{"yapnesia", "--help"}); err != nil {
		t.Fatal(err)
	}
	if cmd.Name != "yapnesia" || !strings.Contains(out.String(), "yapnesia") {
		t.Fatalf("help does not identify yapnesia: %q", out.String())
	}
}

func TestUsageCommandHelp(t *testing.T) {
	cmd := newCommand()
	var out bytes.Buffer
	cmd.Writer = &out
	if err := cmd.Run(t.Context(), []string{"yapnesia", "usage", "--help"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "yapnesia usage") {
		t.Fatalf("usage help did not dispatch to the usage subcommand: %q", out.String())
	}
}

func TestDispatchesTUIByDefaultAndKeepsSubcommands(t *testing.T) {
	for _, tc := range []struct{ arg, want string }{
		{"", "tui"}, {"run", "tui"}, {"r", "tui"}, {"start", "tui"}, {"daemon", "daemon"}, {"--help", ""},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			cmd := newCommand()
			cmd.Writer = io.Discard
			var got string
			tui := func(context.Context, *cli.Command) error { got = "tui"; return nil }
			if cmd.Action != nil {
				cmd.Action = tui
			}
			cmd.Command("run").Action = tui
			cmd.Command("daemon").Action = func(context.Context, *cli.Command) error { got = "daemon"; return nil }
			args := []string{"yapnesia"}
			if tc.arg != "" {
				args = append(args, tc.arg)
			}
			if err := cmd.Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("yapnesia %s dispatched %q; want %q", tc.arg, got, tc.want)
			}
		})
	}
}

func TestUnknownArgumentDoesNotEnterTUI(t *testing.T) {
	cmd := newCommand()
	cmd.Writer = io.Discard
	if err := cmd.Run(t.Context(), []string{"yapnesia", "not-a-command"}); err == nil || !strings.Contains(err.Error(), `unexpected argument "not-a-command"`) {
		t.Fatalf("yapnesia not-a-command returned %v", err)
	}
}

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
			args := []string{"yapnesia", tc.command}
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
