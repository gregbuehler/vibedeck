package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/gregbuehler/vibedeckd/internal/types"
	"github.com/tetratelabs/wazero"
)

type Server struct {
	mu                sync.RWMutex
	config            types.Config
	path              string
	static            fs.FS
	token             string
	activity          []types.Activity
	pluginDir         string
	pluginSessions    map[string]bool
	feedback          map[string]types.Feedback
	clients           map[string]types.Client
	clientsPath       string
	secrets           map[string]string
	secretsPath       string
	httpClient        *http.Client
	finnhubBaseURL    string
	stockLast         map[string]time.Time
	stockHistoryAt    map[string]time.Time
	stockHistory      map[string][]float64
	stockSamples      map[string][]float64
	stockSentiment    map[string]insiderSentiment
	stockSentimentAt  map[string]time.Time
	homeAssistantLast map[string]time.Time
	prometheusLast    map[string]time.Time
	codexLast         map[string]time.Time
	fetchCodexLimits  func(context.Context) (codexRateLimitsResponse, error)
	clockZones        map[string]int
	weatherZones      map[string]int
	weatherViews      map[string]weatherView
	weatherByZIP      map[string]weatherSnapshot
	weatherFetching   map[string]bool
}

func New(path string, static fs.FS, token string) (*Server, error) {
	s := &Server{path: path, static: static, token: token, pluginDir: filepath.Join(filepath.Dir(path), "plugins"), pluginSessions: map[string]bool{}, feedback: map[string]types.Feedback{}, clients: map[string]types.Client{}, clientsPath: filepath.Join(filepath.Dir(path), "clients.json"), secrets: map[string]string{}, secretsPath: filepath.Join(filepath.Dir(path), "secrets.json"), httpClient: &http.Client{Timeout: 10 * time.Second}, finnhubBaseURL: "https://finnhub.io/api/v1", stockLast: map[string]time.Time{}, stockHistoryAt: map[string]time.Time{}, stockHistory: map[string][]float64{}, stockSamples: map[string][]float64{}, stockSentiment: map[string]insiderSentiment{}, stockSentimentAt: map[string]time.Time{}, homeAssistantLast: map[string]time.Time{}, prometheusLast: map[string]time.Time{}, codexLast: map[string]time.Time{}, clockZones: map[string]int{}, weatherZones: map[string]int{}, weatherViews: map[string]weatherView{}, weatherByZIP: map[string]weatherSnapshot{}, weatherFetching: map[string]bool{}, config: types.DefaultConfig()}
	s.fetchCodexLimits = s.queryCodexRateLimits
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &s.config); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if normalizeConfig(&s.config) {
		if err := s.save(s.config); err != nil {
			return nil, err
		}
	}
	if os.IsNotExist(err) {
		if err := s.save(s.config); err != nil {
			return nil, err
		}
	}
	if err := s.loadClients(); err != nil {
		return nil, err
	}
	if err := s.loadSecrets(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/sdk" {
		s.sdkHandler(w, r)
		return
	}
	if len(r.URL.Path) >= len("/api/") && r.URL.Path[:len("/api/")] == "/api/" && s.token != "" && r.Header.Get("Authorization") != "Bearer "+s.token {
		http.Error(w, "authorization required", http.StatusUnauthorized)
		return
	}
	switch {
	case r.URL.Path == "/api/v1/health":
		s.json(w, http.StatusOK, map[string]string{"status": "ok"})
	case r.URL.Path == "/api/v1/config":
		s.configHandler(w, r)
	case r.URL.Path == "/api/v1/events" && r.Method == http.MethodPost:
		s.eventHandler(w, r)
	case r.URL.Path == "/api/v1/actions/test" && r.Method == http.MethodPost:
		s.testActionHandler(w, r)
	case r.URL.Path == "/api/v1/activity" && r.Method == http.MethodGet:
		s.activityHandler(w, r)
	case r.URL.Path == "/api/v1/feedback":
		s.feedbackHandler(w, r)
	case r.URL.Path == "/api/v1/clients" && r.Method == http.MethodGet:
		s.clientsHandler(w, r)
	case r.URL.Path == "/api/v1/clients/register" && r.Method == http.MethodPut:
		s.registerClientHandler(w, r)
	case r.URL.Path == "/api/v1/plugins" && r.Method == http.MethodGet:
		s.pluginsHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/builtin" && r.Method == http.MethodGet:
		s.builtinPluginsHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/health" && r.Method == http.MethodGet:
		s.pluginHealthHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/import" && r.Method == http.MethodPost:
		s.importPluginHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/stocks":
		s.stocksHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/stocks/credential" && r.Method == http.MethodPut:
		s.stockCredentialHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/home-assistant":
		s.homeAssistantHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/home-assistant/credential" && r.Method == http.MethodPut:
		s.homeAssistantCredentialHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/home-assistant/entities" && r.Method == http.MethodGet:
		s.homeAssistantEntitiesHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/prometheus":
		s.prometheusHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/prometheus/credential" && r.Method == http.MethodPut:
		s.prometheusCredentialHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/diagnostics" && r.Method == http.MethodGet:
		s.diagnosticsStatusHandler(w, r)
	case r.URL.Path == "/api/v1/plugins/diagnostics/latest" && r.Method == http.MethodGet:
		s.latestDiagnosticsHandler(w, r)
	case len(r.URL.Path) > len("/api/v1/webhooks/") && r.URL.Path[:len("/api/v1/webhooks/")] == "/api/v1/webhooks/" && r.Method == http.MethodPost:
		s.webhookHandler(w, r)
	default:
		http.FileServer(http.FS(s.static)).ServeHTTP(w, r)
	}
}

func (s *Server) pluginsHandler(w http.ResponseWriter, _ *http.Request) {
	plugins, err := s.plugins()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.json(w, http.StatusOK, plugins)
}
func (s *Server) importPluginHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 50<<20)
	if err := r.ParseMultipartForm(50 << 20); err != nil {
		http.Error(w, "plugin upload must be under 50 MiB", 400)
		return
	}
	file, _, err := r.FormFile("bundle")
	if err != nil {
		http.Error(w, "missing bundle", 400)
		return
	}
	defer file.Close()
	temp, err := os.CreateTemp("", "streamdeckd-plugin-*.streamDeckPlugin")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer os.Remove(temp.Name())
	if _, err = io.Copy(temp, file); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	temp.Close()
	plugin, err := s.extractPlugin(temp.Name())
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.record("plugin", "imported "+plugin.Name, nil)
	s.json(w, http.StatusCreated, plugin)
}

func (s *Server) plugins() ([]types.Plugin, error) {
	entries, err := os.ReadDir(s.pluginDir)
	if os.IsNotExist(err) {
		return []types.Plugin{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []types.Plugin{}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(s.pluginDir, e.Name(), "package.json"))
		if err != nil {
			continue
		}
		var p types.Plugin
		if json.Unmarshal(b, &p) == nil {
			p.Connected = s.pluginSessions[p.UUID]
			out = append(out, p)
		}
	}
	return out, nil
}

// sdkHandler is the first piece of the Stream Deck SDK host. Compatible plugins
// connect locally, register their UUID, and remain visible as connected. Plugin
// execution and action-message bridging are intentionally added separately.
func (s *Server) sdkHandler(w http.ResponseWriter, r *http.Request) {
	if s.token != "" && r.URL.Query().Get("token") != s.token {
		http.Error(w, "authorization required", http.StatusUnauthorized)
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	c, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	var registration struct {
		Event      string `json:"event"`
		PluginUUID string `json:"pluginUUID"`
	}
	if err := c.ReadJSON(&registration); err != nil || registration.Event != "registerPlugin" || registration.PluginUUID == "" {
		return
	}
	s.mu.Lock()
	s.pluginSessions[registration.PluginUUID] = true
	s.mu.Unlock()
	s.record("plugin", "connected "+registration.PluginUUID, nil)
	defer func() {
		s.mu.Lock()
		delete(s.pluginSessions, registration.PluginUUID)
		s.mu.Unlock()
		s.record("plugin", "disconnected "+registration.PluginUUID, nil)
	}()
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
	}
}
func (s *Server) extractPlugin(bundle string) (types.Plugin, error) {
	archive, err := zip.OpenReader(bundle)
	if err != nil {
		return types.Plugin{}, fmt.Errorf("open bundle: %w", err)
	}
	defer archive.Close()
	var manifest *zip.File
	for _, f := range archive.File {
		if strings.HasSuffix(f.Name, ".sdPlugin/manifest.json") || f.Name == "manifest.json" {
			manifest = f
			break
		}
	}
	if manifest == nil {
		return types.Plugin{}, fmt.Errorf("bundle has no manifest.json")
	}
	if filepath.Clean(manifest.Name) != "manifest.json" {
		return types.Plugin{}, fmt.Errorf("manifest.json must be at the package root")
	}
	r, err := manifest.Open()
	if err != nil {
		return types.Plugin{}, err
	}
	defer r.Close()
	var raw struct {
		Format  string               `json:"format"`
		ID      string               `json:"id"`
		Name    string               `json:"name"`
		Version string               `json:"version"`
		Actions []types.PluginAction `json:"actions"`
		Runtime *types.PluginRuntime `json:"runtime"`
	}
	if err = json.NewDecoder(r).Decode(&raw); err != nil {
		return types.Plugin{}, fmt.Errorf("parse manifest: %w", err)
	}
	if raw.Format != "vibedeck.plugin/v1" {
		return types.Plugin{}, fmt.Errorf("unsupported package format %q; expected vibedeck.plugin/v1", raw.Format)
	}
	if raw.ID == "" || raw.Name == "" || raw.Version == "" || len(raw.Actions) == 0 {
		return types.Plugin{}, fmt.Errorf("manifest requires id, name, version, and at least one action")
	}
	if raw.Runtime != nil && (raw.Runtime.Kind != "wasm" || raw.Runtime.Module == "" || raw.Runtime.Entrypoint == "") {
		return types.Plugin{}, fmt.Errorf("runtime must be wasm with module and entrypoint")
	}
	for _, action := range raw.Actions {
		if action.ID == "" || action.Name == "" {
			return types.Plugin{}, fmt.Errorf("each action requires id and name")
		}
		if raw.Runtime != nil {
			continue
		}
		if action.Handler.Kind != "http" && action.Handler.Kind != "webhook" {
			return types.Plugin{}, fmt.Errorf("action %q must use an http or webhook handler", action.ID)
		}
		if action.Handler.URL == "" {
			return types.Plugin{}, fmt.Errorf("action %q handler URL is required", action.ID)
		}
	}
	p := types.Plugin{
		Format: "vibedeck.plugin/v1", UUID: raw.ID, Name: raw.Name, Version: raw.Version,
		Actions: raw.Actions, Runtime: raw.Runtime, Compatibility: "VibeDeck package v1; declarative HTTP/webhook actions enabled",
	}
	if raw.Runtime != nil {
		p.Compatibility = "VibeDeck package v1; constrained WASM action runtime enabled"
	}
	return s.installPackage(archive, manifest.Name, p)
}

func (s *Server) installPackage(archive *zip.ReadCloser, manifestName string, p types.Plugin) (types.Plugin, error) {
	target := filepath.Join(s.pluginDir, p.UUID)
	if err := os.RemoveAll(target); err != nil {
		return p, err
	}
	if err := os.MkdirAll(target, 0750); err != nil {
		return p, err
	}
	for _, f := range archive.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Clean(f.Name)
		isRuntime := p.Runtime != nil && name == filepath.Clean(p.Runtime.Module)
		if name != manifestName && !isRuntime && !strings.HasPrefix(name, "assets"+string(filepath.Separator)) && !strings.HasPrefix(name, "README") {
			continue
		}
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			return p, fmt.Errorf("unsafe bundle path")
		}
		out := filepath.Join(target, name)
		if !strings.HasPrefix(out, target+string(os.PathSeparator)) && out != target {
			return p, fmt.Errorf("unsafe bundle path")
		}
		if err := os.MkdirAll(filepath.Dir(out), 0750); err != nil {
			return p, err
		}
		in, err := f.Open()
		if err != nil {
			return p, err
		}
		dest, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
		if err == nil {
			_, err = io.Copy(dest, in)
			dest.Close()
		}
		in.Close()
		if err != nil {
			return p, err
		}
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := os.WriteFile(filepath.Join(target, "package.json"), b, 0640); err != nil {
		return p, err
	}
	return p, nil
}

func IsLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	return err == nil && (host == "localhost" || net.ParseIP(host).IsLoopback())
}

func (s *Server) configHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		defer s.mu.RUnlock()
		s.json(w, http.StatusOK, s.config)
	case http.MethodPut:
		var c types.Config
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&c); err != nil {
			http.Error(w, "invalid JSON: "+err.Error(), 400)
			return
		}
		if err := c.Validate(); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := s.save(c); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		s.mu.Lock()
		s.config = c
		s.mu.Unlock()
		go s.renderPluginBindings(c)
		s.json(w, http.StatusOK, c)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) eventHandler(w http.ResponseWriter, r *http.Request) {
	var e types.Event
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		http.Error(w, "invalid event", 400)
		return
	}
	s.dispatch(e)
	w.WriteHeader(http.StatusAccepted)
}
func (s *Server) testActionHandler(w http.ResponseWriter, r *http.Request) {
	var a types.Action
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		http.Error(w, "invalid action", 400)
		return
	}
	candidate := types.Config{Bindings: []types.Binding{{Control: "test", Event: "test", Action: a}}}
	if err := candidate.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.record("action", "manual test started", nil)
	go s.run(a)
	w.WriteHeader(http.StatusAccepted)
}
func (s *Server) activityHandler(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.json(w, http.StatusOK, s.activity)
}
func (s *Server) feedbackHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		defer s.mu.RUnlock()
		out := make([]types.Feedback, 0, len(s.feedback))
		for _, feedback := range s.feedback {
			out = append(out, feedback)
		}
		s.json(w, http.StatusOK, out)
	case http.MethodPut:
		var feedback types.Feedback
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&feedback); err != nil || !validFeedback(feedback) {
			http.Error(w, "invalid feedback", http.StatusBadRequest)
			return
		}
		s.setFeedback(feedback)
		s.json(w, http.StatusOK, feedback)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func (s *Server) clientsHandler(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	clients := make([]types.Client, 0, len(s.clients))
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	s.json(w, http.StatusOK, clients)
}

// registerClientHandler is an administrator-only temporary registration endpoint.
// vibedeck-client will replace it with mutually authenticated enrollment.
func (s *Server) registerClientHandler(w http.ResponseWriter, r *http.Request) {
	var client types.Client
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&client); err != nil || !validClient(client) {
		http.Error(w, "invalid client registration", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.clients[client.ID] = client
	err := s.saveClientsLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.record("client", "registered "+client.ID, nil)
	s.json(w, http.StatusOK, client)
}
func validClient(client types.Client) bool {
	if client.ID == "" || client.DisplayName == "" || (client.Platform != "macos" && client.Platform != "windows" && client.Platform != "linux") {
		return false
	}
	seen := map[string]bool{}
	for _, capability := range client.Capabilities {
		if capability.ID == "" || capability.Name == "" || (capability.Kind != "boolean" && capability.Kind != "number" && capability.Kind != "command") || seen[capability.ID] {
			return false
		}
		seen[capability.ID] = true
	}
	return true
}
func (s *Server) loadClients() error {
	b, err := os.ReadFile(s.clientsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var clients []types.Client
	if err := json.Unmarshal(b, &clients); err != nil {
		return fmt.Errorf("parse clients: %w", err)
	}
	for _, client := range clients {
		if !validClient(client) {
			return fmt.Errorf("invalid client %q", client.ID)
		}
		s.clients[client.ID] = client
	}
	return nil
}
func (s *Server) saveClientsLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.clientsPath), 0750); err != nil {
		return err
	}
	clients := make([]types.Client, 0, len(s.clients))
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	b, err := json.MarshalIndent(clients, "", "  ")
	if err != nil {
		return err
	}
	temp := s.clientsPath + ".tmp"
	if err := os.WriteFile(temp, b, 0600); err != nil {
		return err
	}
	return os.Rename(temp, s.clientsPath)
}
func validFeedback(f types.Feedback) bool {
	if f.Control == "key" {
		return f.Index >= 0 && f.Index < 8
	}
	if f.Control == "dial" {
		return f.Index >= 0 && f.Index < 4
	}
	return f.Control == "touchscreen" && f.Index == 0
}
func (s *Server) setFeedback(f types.Feedback) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.feedback[f.Page+":"+f.Control+fmt.Sprint(":", f.Index)] = f
}
func (s *Server) webhookHandler(w http.ResponseWriter, r *http.Request) {
	e := r.URL.Path[len("/api/v1/webhooks/"):]
	s.record("webhook", "received "+e, nil)
	s.dispatch(types.Event{Control: "webhook", Event: e})
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) dispatch(e types.Event) {
	s.record("event", fmt.Sprintf("%s %d %s", e.Control, e.Index+1, e.Event), nil)
	s.mu.RLock()
	c := s.config
	s.mu.RUnlock()
	for _, b := range c.Bindings {
		if b.Page == c.ActivePage && b.Matches(e) {
			if b.Plugin != "" {
				s.record("plugin", "input "+b.Plugin, nil)
				go s.runPlugin(b, e)
			} else {
				s.record("action", "started "+b.Action.Kind, nil)
				go s.runWithEvent(b.Action, e)
			}
		}
	}
}

// runPlugin gives a plugin instance the complete device lifecycle. There is no
// binding-level event selector: each plugin decides which inputs are meaningful.
func (s *Server) runPlugin(binding types.Binding, event types.Event) {
	switch binding.Plugin {
	case "vibedeck.stock-watchlist":
		// A press/push/short touch is the plugin's explicit manual-refresh gesture.
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			s.refreshStockBinding(binding)
		}
	case "vibedeck.command":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			s.runWithEvent(types.Action{Kind: "command", Command: stringSetting(binding.Settings, "command")}, event)
		}
	case "vibedeck.navigate":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			s.runWithEvent(types.Action{Kind: "navigate", TargetPage: stringSetting(binding.Settings, "targetPage")}, event)
		}
	case "vibedeck.home-assistant":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			go s.homeAssistantPress(binding)
		} else if event.Event == "hold" {
			go s.homeAssistantHold(binding)
		}
	case "vibedeck.prometheus":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			go s.refreshPrometheus(binding)
		}
	case "vibedeck.codex-quota":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			go s.refreshCodexQuota(binding)
		}
	case "vibedeck.world-clock":
		if event.Event == "turn" {
			s.rotateClock(binding, event)
		}
	case "vibedeck.weather":
		if event.Event == "turn" {
			s.rotateWeather(binding, event)
		} else if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			s.cycleWeatherView(binding)
		}
	case "vibedeck.diagnostics":
		if event.Event == "press" || event.Event == "push" || event.Event == "short" {
			feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index, Label: "Diagnostics\nCapturing...", Value: "Diagnostics\nCapturing...", Color: "#55441f", Display: &types.Display{Kind: "status", Title: "SYSTEM DIAGNOSTICS", Primary: "CAPTURING"}}
			s.setFeedback(feedback)
			s.captureDiagnostics(binding)
		}
	case "vibedeck.legacy-action":
		if event.Event == stringSetting(binding.Settings, "event") {
			s.runWithEvent(binding.Action, event)
		}
	default:
		s.record("plugin", "unknown plugin "+binding.Plugin, boolPtr(false))
	}
}

func stringSetting(settings map[string]any, key string) string {
	value, _ := settings[key].(string)
	return value
}
func (s *Server) run(a types.Action) {
	s.runWithEvent(a, types.Event{})
}

func (s *Server) runWithEvent(a types.Action, event types.Event) {
	if a.Feedback != nil && validFeedback(*a.Feedback) {
		s.setFeedback(*a.Feedback)
	}
	ok := true
	message := a.Kind
	switch a.Kind {
	case "command":
		if a.Command != "" {
			err := exec.Command("/bin/sh", "-c", a.Command).Run()
			ok = err == nil
			if err != nil {
				message += ": " + err.Error()
			}
		}
	case "webhook":
		if a.URL != "" {
			response, err := http.Post(a.URL, "application/json", nil)
			ok = err == nil && response != nil && response.StatusCode < 400
			if response != nil {
				response.Body.Close()
			}
			if err != nil {
				message += ": " + err.Error()
			}
		}
	case "systemd":
		err := exec.Command("systemctl", "--user", a.Verb, a.Service).Run()
		ok = err == nil
		message = "systemd " + a.Verb + " " + a.Service
		if err != nil {
			message += ": " + err.Error()
		}
	case "http":
		req, err := http.NewRequest(a.Method, a.URL, bytes.NewBufferString(a.Body))
		if err != nil {
			ok = false
			message = "http: " + err.Error()
			break
		}
		if a.Body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for key, value := range a.Headers {
			req.Header.Set(key, value)
		}
		response, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		ok = err == nil && response != nil && response.StatusCode < 400
		message = "http " + a.Method + " " + a.URL
		if response != nil {
			message += " (" + response.Status + ")"
			response.Body.Close()
		}
		if err != nil {
			message += ": " + err.Error()
		}
	case "multi":
		message = "multi action"
		for _, step := range a.Steps {
			s.runWithEvent(step, event)
		}
	case "ssh":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		target := a.Host
		if a.User != "" {
			target = a.User + "@" + target
		}
		args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10"}
		if a.Port != 0 {
			args = append(args, "-p", fmt.Sprint(a.Port))
		}
		args = append(args, target, a.Command)
		err := exec.CommandContext(ctx, "ssh", args...).Run()
		ok = err == nil
		message = "ssh " + target
		if err != nil {
			message += ": " + err.Error()
		}
	case "extension":
		handler, err := s.extensionHandler(a, event)
		if err != nil {
			ok = false
			message = "extension: " + err.Error()
			break
		}
		handler = expandSettings(handler, a.Settings)
		s.runWithEvent(handler, event)
		return
	case "navigate":
		s.mu.Lock()
		s.config.ActivePage = a.TargetPage
		err := s.save(s.config)
		s.mu.Unlock()
		ok = err == nil
		message = "navigate " + a.TargetPage
		if err != nil {
			message += ": " + err.Error()
		}
	}
	s.record("action", message, &ok)
}

func normalizeConfig(config *types.Config) bool {
	changed := false
	if len(config.Pages) == 0 {
		config.Pages = []types.Page{{ID: "home", Name: "Home"}}
		changed = true
	}
	if config.ActivePage == "" {
		config.ActivePage = config.Pages[0].ID
		changed = true
	}
	for index := range config.Bindings {
		if config.Bindings[index].Page == "" {
			config.Bindings[index].Page = config.ActivePage
			changed = true
		}
		binding := &config.Bindings[index]
		if (binding.Control == "key" || binding.Control == "dial" || binding.Control == "touchscreen") && binding.Plugin == "" {
			if binding.Event == "press" && binding.Action.Kind == "command" {
				binding.Plugin = "vibedeck.command"
				binding.Settings = map[string]any{"command": binding.Action.Command}
				binding.Action = types.Action{}
			} else if binding.Event == "press" && binding.Action.Kind == "navigate" {
				binding.Plugin = "vibedeck.navigate"
				binding.Settings = map[string]any{"targetPage": binding.Action.TargetPage}
				binding.Action = types.Action{}
			} else {
				binding.Plugin = "vibedeck.legacy-action"
				binding.Settings = map[string]any{"event": binding.Event}
			}
			binding.Event = ""
			binding.Label, binding.Color, binding.FontSize, binding.TextAlign = "", "", 0, ""
			changed = true
		}
	}
	return changed
}

func (s *Server) extensionHandler(a types.Action, event types.Event) (types.Action, error) {
	b, err := os.ReadFile(filepath.Join(s.pluginDir, a.Extension, "package.json"))
	if err != nil {
		return types.Action{}, fmt.Errorf("load extension %q: %w", a.Extension, err)
	}
	var extension types.Plugin
	if err := json.Unmarshal(b, &extension); err != nil {
		return types.Action{}, fmt.Errorf("parse extension %q: %w", a.Extension, err)
	}
	if extension.Runtime != nil && extension.Runtime.Kind == "wasm" {
		return s.wasmHandler(extension, a, event)
	}
	for _, action := range extension.Actions {
		if action.ID == a.ExtensionAction {
			return action.Handler, nil
		}
	}
	return types.Action{}, fmt.Errorf("extension action %q was not found", a.ExtensionAction)
}

// wasmHandler executes a package module without WASI or host imports. The guest
// can only transform its JSON input into one HTTP/webhook action; it has no direct
// filesystem, process, or network access.
func (s *Server) wasmHandler(extension types.Plugin, binding types.Action, event types.Event) (types.Action, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wasm, err := os.ReadFile(filepath.Join(s.pluginDir, extension.UUID, extension.Runtime.Module))
	if err != nil {
		return types.Action{}, fmt.Errorf("load wasm module: %w", err)
	}
	runtime := wazero.NewRuntime(ctx)
	defer runtime.Close(ctx)
	module, err := runtime.Instantiate(ctx, wasm)
	if err != nil {
		return types.Action{}, fmt.Errorf("instantiate wasm module: %w", err)
	}
	memory := module.Memory()
	alloc := module.ExportedFunction("vibedeck_alloc")
	handle := module.ExportedFunction(extension.Runtime.Entrypoint)
	if memory == nil || alloc == nil || handle == nil {
		return types.Action{}, fmt.Errorf("wasm module must export memory, vibedeck_alloc, and %s", extension.Runtime.Entrypoint)
	}
	input, err := json.Marshal(map[string]any{"action": binding.ExtensionAction, "settings": binding.Settings, "event": event})
	if err != nil {
		return types.Action{}, fmt.Errorf("encode wasm input: %w", err)
	}
	allocated, err := alloc.Call(ctx, uint64(len(input)))
	if err != nil || len(allocated) != 1 {
		return types.Action{}, fmt.Errorf("wasm allocation failed: %w", err)
	}
	inputPtr := uint32(allocated[0])
	if ok := memory.Write(inputPtr, input); !ok {
		return types.Action{}, fmt.Errorf("wasm allocation is outside guest memory")
	}
	result, err := handle.Call(ctx, uint64(inputPtr), uint64(len(input)))
	if err != nil || len(result) != 1 {
		return types.Action{}, fmt.Errorf("wasm handler failed: %w", err)
	}
	outputPtr, outputLen := uint32(result[0]>>32), uint32(result[0])
	output, ok := memory.Read(outputPtr, outputLen)
	if !ok || outputLen > 1<<20 {
		return types.Action{}, fmt.Errorf("wasm returned an invalid action payload")
	}
	var action types.Action
	if err := json.Unmarshal(output, &action); err != nil {
		return types.Action{}, fmt.Errorf("parse wasm action: %w", err)
	}
	if action.Kind != "http" && action.Kind != "webhook" || action.URL == "" {
		return types.Action{}, fmt.Errorf("wasm may return only an HTTP or webhook action with a URL")
	}
	return action, nil
}

func expandSettings(action types.Action, settings map[string]any) types.Action {
	expand := func(input string) string {
		for key, setting := range settings {
			input = strings.ReplaceAll(input, "${settings."+key+"}", fmt.Sprint(setting))
		}
		return input
	}
	action.URL = expand(action.URL)
	action.Body = expand(action.Body)
	for key, value := range action.Headers {
		action.Headers[key] = expand(value)
	}
	return action
}
func (s *Server) record(kind, message string, ok *bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activity = append([]types.Activity{{At: time.Now().UTC(), Kind: kind, Message: message, OK: ok}}, s.activity...)
	if len(s.activity) > 100 {
		s.activity = s.activity[:100]
	}
}
func (s *Server) save(c types.Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, b, 0600); err != nil {
		return err
	}
	return os.Rename(temp, s.path)
}
func (s *Server) json(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
