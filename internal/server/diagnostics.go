package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

const diagnosticLookback = "14 days ago"

type diagnosticCommand struct {
	name string
	args []string
}

type diagnosticResult struct {
	name string
	data []byte
	err  error
}

type cappedBuffer struct {
	data      bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.data.Len()
	if remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		_, _ = b.data.Write(p[:remaining])
	}
	if remaining < len(p) {
		b.truncated = true
	}
	return len(p), nil
}

func (s *Server) captureDiagnostics(binding types.Binding) {
	started := time.Now()
	commands := diagnosticCommands()
	results := make([]diagnosticResult, len(commands))
	workers := 4
	if len(commands) < workers {
		workers = len(commands)
	}

	var next sync.WaitGroup
	indexes := make(chan int)
	for worker := 0; worker < workers; worker++ {
		next.Add(1)
		go func() {
			defer next.Done()
			for index := range indexes {
				results[index] = runDiagnosticCommand(commands[index])
			}
		}()
	}
	for index := range commands {
		indexes <- index
	}
	close(indexes)
	next.Wait()

	path, err := writeDiagnosticsArchive(started, results)
	if err != nil {
		feedback := diagnosticFeedback(binding, "Capture\nFailed", "#5b2028", "FAILED", "CHECK VIBEDECK LOG")
		s.setFeedback(feedback)
		s.record("diagnostics", "capture failed: "+err.Error(), boolPtr(false))
		return
	}

	failed := 0
	for _, result := range results {
		if result.err != nil {
			failed++
		}
	}
	label, color, secondary := "Diagnostics\nSaved", "#173d2a", "READY TO DOWNLOAD"
	if failed > 0 {
		label, color = "Diagnostics\nSaved*", "#55441f"
		secondary = fmt.Sprintf("%d COMMANDS HAD ERRORS", failed)
	}
	s.setFeedback(diagnosticFeedback(binding, label, color, "REPORT SAVED", secondary))
	s.record("diagnostics", fmt.Sprintf("saved %s; %d of %d commands had errors", filepath.Base(path), failed, len(results)), boolPtr(true))
}

func diagnosticFeedback(binding types.Binding, label, color, primary, secondary string) types.Feedback {
	return types.Feedback{
		Page: binding.Page, Control: binding.Control, Index: binding.Index,
		Label: label, Value: label, Color: color,
		Display: &types.Display{Kind: "status", Title: "SYSTEM DIAGNOSTICS", Primary: primary, Secondary: secondary},
	}
}

func diagnosticCommands() []diagnosticCommand {
	since := "--since=" + diagnosticLookback
	return []diagnosticCommand{
		{name: "host.txt", args: []string{"hostnamectl"}},
		{name: "time.txt", args: []string{"date", "--iso-8601=seconds"}},
		{name: "kernel-version.txt", args: []string{"uname", "-a"}},
		{name: "uptime.txt", args: []string{"uptime"}},
		{name: "memory.txt", args: []string{"free", "-h"}},
		{name: "storage.txt", args: []string{"df", "-hT"}},
		{name: "processes.txt", args: []string{"ps", "-eo", "pid,ppid,state,comm,%cpu,%mem,etime", "--sort=-%cpu"}},
		{name: "network-addresses.txt", args: []string{"ip", "-details", "-statistics", "address"}},
		{name: "network-routes.txt", args: []string{"ip", "route", "show", "table", "all"}},
		{name: "network-sockets.txt", args: []string{"ss", "-ltnp"}},
		{name: "network-manager.txt", args: []string{"nmcli", "general", "status"}},
		{name: "system-services.txt", args: []string{"systemctl", "--no-pager", "--full", "status", "sshd.service", "NetworkManager.service"}},
		{name: "failed-system-services.txt", args: []string{"systemctl", "--failed", "--no-pager", "--full"}},
		{name: "user-services.txt", args: []string{"systemctl", "--user", "--no-pager", "--full", "status", "vibedeckd.service", "vibedeckd-hid.service"}},
		{name: "failed-user-services.txt", args: []string{"systemctl", "--user", "--failed", "--no-pager", "--full"}},
		{name: "boot-history.txt", args: []string{"journalctl", "--list-boots", "--no-pager"}},
		{name: "recent-journal.txt", args: []string{"journalctl", "--no-pager", "--output=short-iso-precise", "--all", "-n", "20000", since}},
		{name: "warning-journal.txt", args: []string{"journalctl", "--no-pager", "--output=short-iso-precise", "--all", "-p", "warning..alert", "-n", "10000", since}},
		{name: "kernel-journal.txt", args: []string{"journalctl", "--no-pager", "--output=short-iso-precise", "--all", "--kernel", "-n", "10000", since}},
		{name: "ssh-network-journal.txt", args: []string{"journalctl", "--no-pager", "--output=short-iso-precise", "--all", "-u", "sshd.service", "-u", "NetworkManager.service", "-u", "systemd-logind.service", "-n", "10000", since}},
		{name: "vibedeck-journal.txt", args: []string{"journalctl", "--user", "--no-pager", "--output=short-iso-precise", "--all", "-u", "vibedeckd.service", "-u", "vibedeckd-hid.service", "-n", "10000", since}},
		{name: "boot-and-session-history.txt", args: []string{"last", "-xF", "-n", "50"}},
		{name: "core-dumps.txt", args: []string{"coredumpctl", "list", "--no-pager", since}},
	}
}

func runDiagnosticCommand(command diagnosticCommand) diagnosticResult {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	output := &cappedBuffer{limit: 12 << 20}
	cmd := exec.CommandContext(ctx, command.args[0], command.args[1:]...)
	cmd.Stdout = output
	cmd.Stderr = output
	err := cmd.Run()

	var result strings.Builder
	fmt.Fprintf(&result, "$ %s\n", strings.Join(command.args, " "))
	if output.data.Len() > 0 {
		result.Write(output.data.Bytes())
		if !bytes.HasSuffix(output.data.Bytes(), []byte("\n")) {
			result.WriteByte('\n')
		}
	}
	if output.truncated {
		result.WriteString("\n[output truncated at 12 MiB]\n")
	}
	if err != nil {
		fmt.Fprintf(&result, "\n[command error: %v]\n", err)
	}
	return diagnosticResult{name: command.name, data: []byte(result.String()), err: err}
}

func diagnosticsDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "vibedeckd", "diagnostics"), nil
}

func writeDiagnosticsArchive(started time.Time, results []diagnosticResult) (string, error) {
	dir, err := diagnosticsDirectory()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create diagnostics directory: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return "", fmt.Errorf("protect diagnostics directory: %w", err)
	}

	finalPath := filepath.Join(dir, "vibedeck-diagnostics-"+started.UTC().Format("20060102T150405.000000000Z")+".zip")
	temp, err := os.CreateTemp(dir, ".diagnostics-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create archive: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return "", fmt.Errorf("protect archive: %w", err)
	}

	archive := zip.NewWriter(temp)
	failed := 0
	var commandNames []string
	for _, result := range results {
		commandNames = append(commandNames, result.name)
		if result.err != nil {
			failed++
		}
		if err := addDiagnosticFile(archive, result.name, result.data); err != nil {
			_ = archive.Close()
			_ = temp.Close()
			return "", fmt.Errorf("add %s to archive: %w", result.name, err)
		}
	}
	metadata, err := json.MarshalIndent(map[string]any{
		"format":          "vibedeck.diagnostics/v1",
		"capturedAt":      started.Format(time.RFC3339Nano),
		"capturedAtUTC":   started.UTC().Format(time.RFC3339Nano),
		"lookback":        diagnosticLookback,
		"commandCount":    len(results),
		"commandFailures": failed,
		"files":           commandNames,
	}, "", "  ")
	if err != nil {
		_ = archive.Close()
		_ = temp.Close()
		return "", err
	}
	if err := addDiagnosticFile(archive, "capture.json", append(metadata, '\n')); err != nil {
		_ = archive.Close()
		_ = temp.Close()
		return "", fmt.Errorf("add capture metadata: %w", err)
	}
	readme := fmt.Sprintf("VibeDeck System Diagnostics\nCaptured: %s\nLookback: %s\nCommands with errors: %d of %d\n\nThis archive contains local host and journal output for troubleshooting. It is stored only on this machine. Journal entries can include sensitive information; keep the archive private.\n", started.Format(time.RFC3339), diagnosticLookback, failed, len(results))
	if err := addDiagnosticFile(archive, "README.txt", []byte(readme)); err != nil {
		_ = archive.Close()
		_ = temp.Close()
		return "", fmt.Errorf("add report notes: %w", err)
	}
	if err := archive.Close(); err != nil {
		_ = temp.Close()
		return "", fmt.Errorf("finish archive: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return "", fmt.Errorf("sync archive: %w", err)
	}
	if err := temp.Close(); err != nil {
		return "", fmt.Errorf("close archive: %w", err)
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return "", fmt.Errorf("save archive: %w", err)
	}
	return finalPath, nil
}

func addDiagnosticFile(archive *zip.Writer, name string, data []byte) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(0600)
	file, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return err
}

func latestDiagnostics() (string, os.FileInfo, error) {
	dir, err := diagnosticsDirectory()
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	type candidate struct {
		path string
		info os.FileInfo
	}
	var reports []candidate
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "vibedeck-diagnostics-") || !strings.HasSuffix(name, ".zip") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		reports = append(reports, candidate{path: filepath.Join(dir, name), info: info})
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].info.ModTime().After(reports[j].info.ModTime()) })
	if len(reports) == 0 {
		return "", nil, nil
	}
	return reports[0].path, reports[0].info, nil
}

func (s *Server) diagnosticsStatusHandler(w http.ResponseWriter, _ *http.Request) {
	path, info, err := latestDiagnostics()
	if err != nil {
		http.Error(w, "could not read diagnostics status", http.StatusInternalServerError)
		return
	}
	if info == nil {
		s.json(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	s.json(w, http.StatusOK, map[string]any{
		"available": true, "file": filepath.Base(path), "size": info.Size(), "capturedAt": info.ModTime(),
	})
}

func (s *Server) latestDiagnosticsHandler(w http.ResponseWriter, r *http.Request) {
	path, info, err := latestDiagnostics()
	if err != nil {
		http.Error(w, "could not read diagnostic archive", http.StatusInternalServerError)
		return
	}
	if info == nil {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, "could not open diagnostic archive", http.StatusInternalServerError)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
}
