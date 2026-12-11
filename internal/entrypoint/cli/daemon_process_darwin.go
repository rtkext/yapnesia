//go:build darwin && cgo

package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"yapnesia/config"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/infrastructure/filelock"
	"yapnesia/internal/infrastructure/settings"

	"github.com/urfave/cli/v3"
)

const (
	widgetTimeout = 8 * time.Second
	widgetStatus  = 'p'
	widgetReady   = 'r'
	widgetStop    = 'q'
	widgetLease   = "worker.lock"
)

var errWidgetDisabled = errors.New("the native widget is disabled in config (set widget.enabled = true to start it)")

func runDaemon(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return fmt.Errorf("unexpected daemon argument %q", cmd.Args().First())
	}
	dir, err := widgetDir()
	if err != nil {
		return err
	}
	prefs := usecases.NewSettingsUseCase(settings.Repository{})
	if cmd.Name == "_widget" {
		return runWidgetProcess(ctx, dir, prefs)
	}
	ctx, cancel := context.WithTimeout(ctx, widgetTimeout)
	defer cancel()
	switch cmd.Name {
	case "disable":
		if err := prefs.SaveWidgetEnabled(ctx, false); err != nil {
			return err
		}
		return stopWidget(ctx, dir)
	case "stop":
		return stopWidget(ctx, dir)
	case "status":
		pid, err := askWidget(ctx, dir, widgetStatus)
		if err != nil {
			return err
		}
		if pid == 0 {
			_, err = fmt.Fprintln(cmd.Root().Writer, "stopped")
			return err
		}
		_, err = fmt.Fprintf(cmd.Root().Writer, "running (pid %d)\n", pid)
		return err
	default: // daemon, daemon start
		pid, err := startWidget(ctx, dir, prefs)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.Root().Writer, "running (pid %d)\n", pid)
		return err
	}
}

func nativeWidgetSync(prefs usecases.SettingsUseCase) func(context.Context) error {
	var mu sync.Mutex
	return func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		ctx, cancel := context.WithTimeout(ctx, widgetTimeout)
		defer cancel()
		enabled, err := prefs.WidgetEnabled(ctx)
		if err != nil {
			return err
		}
		dir, err := widgetDir()
		if err != nil {
			return err
		}
		if !enabled {
			return stopWidget(ctx, dir)
		}
		_, err = startWidget(ctx, dir, prefs)
		return err
	}
}

func widgetDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(cache) {
		return "", errors.New("the widget requires an absolute user cache path")
	}
	dir := filepath.Join(cache, config.AppID, "widget")
	return dir, checkWidgetDir(dir)
}

func checkWidgetDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return fmt.Errorf("widget state directory must be private and owned by the current user: %s", dir)
	}
	return nil
}

func widgetSocket(dir string, create bool) (string, error) {
	const name = "control.sock"
	path := filepath.Join(dir, name)
	if len(path) < len(syscall.RawSockaddrUnix{}.Path) {
		return path, nil
	}
	// Darwin's fixed sockaddr_un cannot hold deep home directories.
	key := sha256.Sum256([]byte(dir))
	short := filepath.Join("/tmp", fmt.Sprintf("yapnesia-%d-%x", os.Getuid(), key[:8]))
	if create {
		if err := os.Mkdir(short, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return filepath.Join(short, name), checkWidgetDir(short)
}

func startWidget(ctx context.Context, dir string, prefs usecases.SettingsUseCase) (int, error) {
	enabled, err := prefs.WidgetEnabled(ctx)
	if err != nil {
		return 0, err
	}
	if !enabled {
		return 0, errWidgetDisabled
	}
	if pid, err := askWidget(ctx, dir, widgetReady); pid != 0 || err != nil {
		return pid, err
	}
	bin, err := os.Executable()
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	var exit chan error
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if exit == nil && ctx.Err() == nil {
			lease, err := filelock.Try(filepath.Join(dir, widgetLease), os.O_CREATE)
			if err == nil {
				exit, err = spawnWidget(bin, lease)
				lease.Close()
				if err != nil {
					return 0, err
				}
			} else if !errors.Is(err, syscall.EWOULDBLOCK) {
				return 0, err
			}
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("waiting for native widget: %w", ctx.Err())
		case err := <-exit:
			if err != nil {
				return 0, fmt.Errorf("native widget exited during startup (requires a graphical macOS session): %w", err)
			}
			return 0, errors.New("native widget exited during startup")
		case <-tick.C:
			if pid, err := askWidget(ctx, dir, widgetReady); pid != 0 || err != nil {
				return pid, err
			}
		}
	}
}

func spawnWidget(bin string, lease *os.File) (chan error, error) {
	// The lease covers startup before the control socket exists. No terminal or request context is inherited.
	child := exec.Command(bin, "daemon", "_widget")
	child.ExtraFiles = []*os.File{lease}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return nil, err
	}
	exit := make(chan error, 1)
	go func() { exit <- child.Wait() }()
	return exit, nil
}

func stopWidget(ctx context.Context, dir string) error {
	var stoppedPID int
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		request := byte(widgetStop)
		if stoppedPID != 0 {
			request = widgetStatus
		}
		pid, err := askWidget(ctx, dir, request)
		if err != nil {
			return err
		}
		if stoppedPID == 0 {
			stoppedPID = pid
		} else if pid != 0 && pid != stoppedPID {
			return nil // A new worker started after the one we stopped exited.
		}
		lease, err := filelock.Try(filepath.Join(dir, widgetLease), 0)
		if err == nil {
			return lease.Close()
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("stopping native widget: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func askWidget(ctx context.Context, dir string, request byte) (int, error) {
	socket, err := widgetSocket(dir, false)
	if err != nil {
		return 0, err
	}
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	deadline := time.Now().Add(time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write([]byte{request}); errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	var pid int
	if _, err := fmt.Fscan(conn, &pid); errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
		return 0, nil // The worker went away after the connection was opened.
	} else if err != nil {
		return 0, err
	}
	return pid, nil
}

func runWidgetProcess(ctx context.Context, dir string, prefs usecases.SettingsUseCase) error {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	path := filepath.Join(dir, widgetLease)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	lease := os.NewFile(3, path) // spawnWidget passes this open file via Cmd.ExtraFiles.
	inherited, err := lease.Stat()
	if err != nil || !os.SameFile(info, inherited) {
		return errors.New("native widget worker requires an inherited lease")
	}
	defer lease.Close()
	syscall.CloseOnExec(int(lease.Fd()))
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}

	socket, err := widgetSocket(dir, true)
	if err != nil {
		return err
	}
	if parent := filepath.Dir(socket); parent != dir {
		defer os.Remove(parent)
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	pid := os.Getpid()
	pidFile := filepath.Join(dir, "widget.pid")
	if err := os.Remove(pidFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(pidFile, fmt.Appendf(nil, "%d\n", pid), 0o600); err != nil {
		return err
	}
	defer os.Remove(pidFile)
	ready := make(chan struct{})
	go serveWidgetControl(listener, ready, pid, cancel)

	// Recheck after publishing the control endpoint so disable can also stop a pending start.
	enabled, err := prefs.WidgetEnabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return errWidgetDisabled
	}
	go watchWidgetPreference(ctx, prefs, cancel)
	return runWidget(ctx, func() { close(ready) })
}

func watchWidgetPreference(ctx context.Context, prefs usecases.SettingsUseCase, stop func()) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if enabled, err := prefs.WidgetEnabled(ctx); err == nil && !enabled {
				stop()
				return
			}
		}
	}
}

func serveWidgetControl(listener net.Listener, ready <-chan struct{}, pid int, stop func()) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		var request [1]byte
		if _, err := io.ReadFull(conn, request[:]); err == nil {
			switch request[0] {
			case widgetStatus, widgetStop:
				fmt.Fprintln(conn, pid)
			case widgetReady:
				select {
				case <-ready:
					fmt.Fprintln(conn, pid)
				default:
					fmt.Fprintln(conn, 0)
				}
			}
			if request[0] == widgetStop {
				stop()
			}
		}
		conn.Close()
	}
}
