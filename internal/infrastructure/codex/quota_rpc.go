package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"ass/internal/domain/entity"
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

func readAppServerQuota(ctx context.Context, home string) (entity.QuotaSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--listen", "stdio://")
	for _, variable := range os.Environ() {
		key, _, _ := strings.Cut(variable, "=")
		if key != "CODEX_HOME" && !strings.Contains(key, "OPENAI") && !strings.Contains(key, "CODEX_TOKEN") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return entity.QuotaSnapshot{}, errors.New("could not connect to Codex app-server")
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return entity.QuotaSnapshot{}, errors.New("could not connect to Codex app-server")
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return entity.QuotaSnapshot{}, errors.New("could not start Codex app-server")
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
	scanner.Buffer(make([]byte, 4096), quotaMaxBytes)
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"ass","version":"0.1.0"}}}` + "\n"
	const query = `{"jsonrpc":"2.0","method":"initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"account/rateLimits/read"}` + "\n"
	if _, err := io.WriteString(stdin, init); err != nil || readQuotaRPCResult(scanner, 1) == nil {
		return entity.QuotaSnapshot{}, errors.New("Codex app-server did not initialize")
	}
	if _, err := io.WriteString(stdin, query); err != nil {
		return entity.QuotaSnapshot{}, errors.New("Codex app-server quota request failed")
	}
	var response struct {
		RateLimits struct{ Primary, Secondary *quotaRPCWindow } `json:"rateLimits"`
	}
	if json.Unmarshal(readQuotaRPCResult(scanner, 2), &response) != nil {
		return entity.QuotaSnapshot{}, errors.New("Codex app-server quota unavailable")
	}
	snapshot := normalizeQuota(entity.QuotaAppServer, time.Now(), response.RateLimits.Primary.window(), response.RateLimits.Secondary.window())
	if !snapshot.Available() {
		return entity.QuotaSnapshot{}, errQuotaUnavailable
	}
	return snapshot, nil
}

func readQuotaRPCResult(scanner *bufio.Scanner, id int) json.RawMessage {
	for scanner.Scan() {
		var reply struct {
			ID     int
			Result json.RawMessage
		}
		if json.Unmarshal(scanner.Bytes(), &reply) == nil && reply.ID == id {
			return reply.Result
		}
	}
	return nil
}
