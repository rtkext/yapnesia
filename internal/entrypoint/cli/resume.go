package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"yapnesia/internal/domain/entity"
)

func prepareResume(ctx context.Context, command entity.ResumeCommand) (func() error, error) {
	// Force traversal of the final directory, not just a stat of its entry.
	info, err := os.Stat(command.Dir + string(os.PathSeparator) + ".")
	if err != nil {
		return nil, fmt.Errorf("open project directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a project directory: %s", command.Dir)
	}
	executable, err := exec.LookPath(command.Executable)
	if err != nil {
		return nil, fmt.Errorf("find %s: %w", command.Executable, err)
	}
	if !filepath.IsAbs(executable) {
		executable, err = filepath.Abs(executable)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", command.Executable, err)
		}
	}
	child := exec.CommandContext(ctx, executable, command.Args...)
	child.Dir = command.Dir
	if len(command.Env) != 0 {
		child.Env = append(child.Environ(), command.Env...)
	}
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	return func() error {
		if err := child.Run(); err != nil {
			return fmt.Errorf("resume %s: %w", command.Executable, err)
		}
		return nil
	}, nil
}
