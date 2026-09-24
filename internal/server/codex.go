package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

const codexQuotaDefaultRefresh = 60

type codexRateLimitWindow struct {
	UsedPercent        int    `json:"usedPercent"`
	WindowDurationMins *int64 `json:"windowDurationMins"`
	ResetsAt           *int64 `json:"resetsAt"`
}

type codexRateLimitSnapshot struct {
	LimitID   *string               `json:"limitId"`
	LimitName *string               `json:"limitName"`
	Primary   *codexRateLimitWindow `json:"primary"`
	Secondary *codexRateLimitWindow `json:"secondary"`
}

type codexRateLimitResetCredits struct {
	AvailableCount int `json:"availableCount"`
}

type codexRateLimitsResponse struct {
	OrdinaryUsageAllowed *bool                             `json:"ordinaryUsageAllowed"`
	RateLimits           codexRateLimitSnapshot            `json:"rateLimits"`
	RateLimitsByLimitID  map[string]codexRateLimitSnapshot `json:"rateLimitsByLimitId"`
	ResetCredits         *codexRateLimitResetCredits       `json:"rateLimitResetCredits"`
}

type codexRPCEnvelope struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (s *Server) codexQuotaLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, binding := range bindings {
			if binding.Plugin == "vibedeck.codex-quota" && s.codexQuotaRefreshDue(binding) {
				go s.refreshCodexQuota(binding)
			}
		}
	}
}

func (s *Server) codexQuotaRefreshDue(binding types.Binding) bool {
	refresh := intSetting(binding.Settings, "refreshSeconds")
	if refresh == 0 {
		refresh = codexQuotaDefaultRefresh
	}
	key := stockBindingKey(binding)
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.codexLast[key]) < time.Duration(refresh)*time.Second {
		return false
	}
	s.codexLast[key] = time.Now()
	return true
}

func (s *Server) refreshCodexQuota(binding types.Binding) {
	key := stockBindingKey(binding)
	s.mu.Lock()
	s.codexLast[key] = time.Now()
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	limits, err := s.fetchCodexLimits(ctx)
	if err != nil {
		feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index, Label: "CODEX\nUnavailable", Value: "CODEX\nUnavailable", Color: "#5b3a20", Display: &types.Display{Kind: "quota", Title: "CODEX", Primary: "--", Secondary: "UNAVAILABLE"}}
		s.setFeedback(feedback)
		s.record("plugin", "Codex Quota: "+err.Error(), boolPtr(false))
		return
	}
	feedback, err := codexQuotaFeedback(binding, limits, time.Now())
	if err != nil {
		feedback = types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index, Label: "CODEX\nNo quota data", Value: "CODEX\nNo quota data", Color: "#5b3a20", Display: &types.Display{Kind: "quota", Title: "CODEX", Primary: "--", Secondary: "NO DATA"}}
		s.setFeedback(feedback)
		s.record("plugin", "Codex Quota: "+err.Error(), boolPtr(false))
		return
	}
	s.setFeedback(feedback)
	s.record("plugin", "Codex Quota refreshed", boolPtr(true))
}

func (s *Server) queryCodexRateLimits(ctx context.Context) (codexRateLimitsResponse, error) {
	executable, err := findCodexExecutable()
	if err != nil {
		return codexRateLimitsResponse{}, err
	}
	command := exec.CommandContext(ctx, executable, "app-server", "--stdio")
	stdin, err := command.StdinPipe()
	if err != nil {
		return codexRateLimitsResponse{}, fmt.Errorf("open Codex stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return codexRateLimitsResponse{}, fmt.Errorf("open Codex stdout: %w", err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return codexRateLimitsResponse{}, fmt.Errorf("start Codex app-server: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
	}()

	encoder := json.NewEncoder(stdin)
	messages := []any{
		map[string]any{"method": "initialize", "id": 0, "params": map[string]any{"clientInfo": map[string]string{"name": "vibedeckd", "title": "VibeDeck", "version": "0.1.0"}}},
		map[string]any{"method": "initialized", "params": map[string]any{}},
		map[string]any{"method": "account/rateLimits/read", "id": 1, "params": map[string]any{"excludeResetCreditDetails": true}},
	}
	for _, message := range messages {
		if err := encoder.Encode(message); err != nil {
			return codexRateLimitsResponse{}, fmt.Errorf("write Codex request: %w", err)
		}
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		var envelope codexRPCEnvelope
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil || envelope.ID != 1 {
			continue
		}
		if envelope.Error != nil {
			return codexRateLimitsResponse{}, fmt.Errorf("Codex app-server: %s", envelope.Error.Message)
		}
		var response codexRateLimitsResponse
		if err := json.Unmarshal(envelope.Result, &response); err != nil {
			return codexRateLimitsResponse{}, fmt.Errorf("decode Codex quota: %w", err)
		}
		return response, nil
	}
	if err := scanner.Err(); err != nil {
		return codexRateLimitsResponse{}, fmt.Errorf("read Codex quota: %w", err)
	}
	message := strings.TrimSpace(stderr.String())
	if len(message) > 240 {
		message = message[:240]
	}
	if message != "" {
		return codexRateLimitsResponse{}, fmt.Errorf("Codex app-server stopped: %s", message)
	}
	return codexRateLimitsResponse{}, errors.New("Codex app-server returned no quota data")
}

func findCodexExecutable() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("VIBEDECK_CODEX_BIN")); configured != "" {
		if strings.ContainsRune(configured, os.PathSeparator) {
			if info, err := os.Stat(configured); err == nil && !info.IsDir() {
				return configured, nil
			}
			return "", fmt.Errorf("VIBEDECK_CODEX_BIN does not name a file")
		}
		if executable, err := exec.LookPath(configured); err == nil {
			return executable, nil
		}
		return "", fmt.Errorf("VIBEDECK_CODEX_BIN executable was not found")
	}
	if executable, err := exec.LookPath("codex"); err == nil {
		return executable, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		executable := filepath.Join(home, ".local", "bin", "codex")
		if info, err := os.Stat(executable); err == nil && !info.IsDir() {
			return executable, nil
		}
	}
	return "", errors.New("Codex CLI was not found; set VIBEDECK_CODEX_BIN")
}

func codexQuotaFeedback(binding types.Binding, response codexRateLimitsResponse, now time.Time) (types.Feedback, error) {
	snapshot := response.RateLimits
	if codex, ok := response.RateLimitsByLimitID["codex"]; ok {
		snapshot = codex
	}
	type windowView struct {
		name   string
		window *codexRateLimitWindow
	}
	windows := make([]windowView, 0, 2)
	if snapshot.Primary != nil {
		windows = append(windows, windowView{name: codexWindowName(snapshot.Primary), window: snapshot.Primary})
	}
	if snapshot.Secondary != nil {
		windows = append(windows, windowView{name: codexWindowName(snapshot.Secondary), window: snapshot.Secondary})
	}
	if len(windows) == 0 {
		return types.Feedback{}, errors.New("the account returned no active Codex quota window")
	}
	main := windows[0]
	for _, candidate := range windows[1:] {
		if candidate.window.UsedPercent > main.window.UsedPercent {
			main = candidate
		}
	}

	usageParts := make([]string, 0, len(windows))
	for _, view := range windows {
		usageParts = append(usageParts, fmt.Sprintf("%s %d%%", view.name, view.window.UsedPercent))
	}
	reset := codexResetText(main.window, now)
	tertiary := reset + " reset"
	if burn, ok := codexBurnRate(main.window, now); ok {
		tertiary += " · " + formatCodexBurnRate(burn)
	}
	if response.ResetCredits != nil && response.ResetCredits.AvailableCount > 0 {
		tertiary += fmt.Sprintf(" · %dR", response.ResetCredits.AvailableCount)
	}

	used := main.window.UsedPercent
	color, trend := "#182b20", "up"
	if used >= 85 {
		color, trend = "#321b22", "down"
	} else if used >= 60 {
		color, trend = "#5b3a20", "flat"
	}
	if response.OrdinaryUsageAllowed != nil && !*response.OrdinaryUsageAllowed {
		color, trend = "#321b22", "down"
	}
	title := "CODEX"
	if snapshot.LimitName != nil && strings.TrimSpace(*snapshot.LimitName) != "" && *snapshot.LimitName != "codex" {
		title = strings.ToUpper(*snapshot.LimitName)
	}
	label := title + "\n" + strings.Join(usageParts, " · ") + "\n" + reset + " reset"
	return types.Feedback{
		Page: binding.Page, Control: binding.Control, Index: binding.Index,
		Label: label, Value: label, Color: color,
		Display: &types.Display{Kind: "quota", Title: title, Primary: fmt.Sprintf("%d%%", used), Secondary: main.name + " USED", Tertiary: tertiary, Trend: trend, Progress: used},
	}, nil
}

func codexWindowName(window *codexRateLimitWindow) string {
	if window.WindowDurationMins == nil {
		return "QUOTA"
	}
	minutes := *window.WindowDurationMins
	switch minutes {
	case 300:
		return "5H"
	case 10080:
		return "WEEK"
	}
	if minutes%1440 == 0 {
		return fmt.Sprintf("%dD", minutes/1440)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%dH", minutes/60)
	}
	return fmt.Sprintf("%dM", minutes)
}

func codexBurnRate(window *codexRateLimitWindow, now time.Time) (float64, bool) {
	if window.WindowDurationMins == nil || window.ResetsAt == nil || window.UsedPercent <= 0 {
		return 0, false
	}
	reset := time.Unix(*window.ResetsAt, 0)
	start := reset.Add(-time.Duration(*window.WindowDurationMins) * time.Minute)
	elapsed := now.Sub(start).Hours()
	if elapsed <= 0 || now.After(reset) {
		return 0, false
	}
	return float64(window.UsedPercent) / elapsed * 24, true
}

func codexResetText(window *codexRateLimitWindow, now time.Time) string {
	if window.ResetsAt == nil {
		return "?"
	}
	remaining := time.Unix(*window.ResetsAt, 0).Sub(now)
	if remaining <= 0 {
		return "now"
	}
	minutes := int(remaining.Round(time.Minute) / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	hours := minutes / 60
	if hours < 24 {
		return fmt.Sprintf("%dh %dm", hours, minutes%60)
	}
	return fmt.Sprintf("%dd %dh", hours/24, hours%24)
}

func formatCodexBurnRate(rate float64) string {
	if rate >= 10 {
		return fmt.Sprintf("%.0f%%/d", rate)
	}
	return fmt.Sprintf("%.1f%%/d", rate)
}
