package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
)

type quotaRPCWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	Minutes     *int     `json:"windowDurationMins"`
	ResetsAt    int64    `json:"resetsAt"`
}

func (w *quotaRPCWindow) window() *quotaWindowInput {
	if w == nil {
		return nil
	}
	return &quotaWindowInput{w.UsedPercent, w.Minutes, w.ResetsAt}
}

func readAppServerQuota(ctx context.Context, executable, home string) (entity.QuotaSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "app-server", "--listen", "stdio://")
	var response struct {
		RateLimits struct {
			PlanType           string `json:"planType"`
			Primary, Secondary *quotaRPCWindow
		} `json:"rateLimits"`
	}
	err := withAppServer(ctx, cmd, home, func(stdin io.Writer, scanner *bufio.Scanner) error {
		const query = appServerInitialized + `{"jsonrpc":"2.0","id":2,"method":"account/rateLimits/read"}` + "\n"
		if _, err := io.WriteString(stdin, appServerInitialize); err != nil || readAppServerReply(scanner, 1).Result == nil {
			return errors.New("Codex app-server did not initialize")
		}
		if _, err := io.WriteString(stdin, query); err != nil {
			return errors.New("Codex app-server quota request failed")
		}
		if json.Unmarshal(readAppServerReply(scanner, 2).Result, &response) != nil {
			return errors.New("Codex app-server quota unavailable")
		}
		return nil
	})
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	snapshot := normalizeQuota(entity.QuotaAppServer, time.Now(), response.RateLimits.PlanType, response.RateLimits.Primary.window(), response.RateLimits.Secondary.window())
	if !snapshot.Available() {
		return entity.QuotaSnapshot{}, errQuotaUnavailable
	}
	return snapshot, nil
}

const (
	appServerInitialize  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"yapnesia","version":"0.1.0"}}}` + "\n"
	appServerInitialized = `{"jsonrpc":"2.0","method":"initialized"}` + "\n"
)

func withAppServer(ctx context.Context, cmd *exec.Cmd, home string, run func(io.Writer, *bufio.Scanner) error) error {
	env := cmd.Environ()
	cmd.Env = nil
	for _, variable := range env {
		key, _, _ := strings.Cut(variable, "=")
		if key != "CODEX_HOME" && !strings.Contains(key, "OPENAI") && !strings.Contains(key, "CODEX_TOKEN") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errors.New("could not connect to Codex app-server")
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("could not connect to Codex app-server")
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return errors.New("could not start Codex app-server")
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	stop := context.AfterFunc(ctx, func() {
		_ = stdin.Close()
		_ = stdout.Close()
	})
	defer stop()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	return run(stdin, scanner)
}

type appServerReply struct {
	ID     int
	Result json.RawMessage
	Error  json.RawMessage
}

func readAppServerReply(scanner *bufio.Scanner, id int) appServerReply {
	for scanner.Scan() {
		var reply appServerReply
		if json.Unmarshal(scanner.Bytes(), &reply) == nil && reply.ID == id {
			return reply
		}
	}
	return appServerReply{}
}
