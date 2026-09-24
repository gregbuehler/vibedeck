package server

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

func TestHealthAndConfig(t *testing.T) {
	dir := t.TempDir()
	h, err := New(dir+"/config.json", os.DirFS("../../cmd/vibedeckd/web"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := interface{}(h.static).(fs.FS); !ok {
		t.Fatal("static filesystem missing")
	}

	for _, path := range []string{"/api/v1/health", "/api/v1/config"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: got %d", path, w.Code)
		}
	}
}

func TestWasmExtensionReturnsDeclarativeAction(t *testing.T) {
	dir := t.TempDir()
	extension := types.Plugin{
		UUID:    "org.example.fixture",
		Runtime: &types.PluginRuntime{Kind: "wasm", Module: "runner/fixture.wasm", Entrypoint: "vibedeck_handle"},
	}
	packageDir := filepath.Join(dir, extension.UUID, "runner")
	if err := os.MkdirAll(packageDir, 0750); err != nil {
		t.Fatal(err)
	}
	wasm, err := os.ReadFile("../../testdata/wasm/fixture.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, "fixture.wasm"), wasm, 0640); err != nil {
		t.Fatal(err)
	}
	h := &Server{pluginDir: dir}
	// wasmHandler receives the extension metadata from package.json in normal use.
	// Write only the fields it needs for this focused ABI test.
	packageJSON := `{"uuid":"org.example.fixture","runtime":{"kind":"wasm","module":"runner/fixture.wasm","entrypoint":"vibedeck_handle"}}`
	if err := os.WriteFile(filepath.Join(dir, extension.UUID, "package.json"), []byte(packageJSON), 0640); err != nil {
		t.Fatal(err)
	}
	action, err := h.extensionHandler(types.Action{Extension: extension.UUID, ExtensionAction: "fixture", Settings: map[string]any{"ignored": true}}, types.Event{})
	if err != nil {
		t.Fatal(err)
	}
	if action.Kind != "http" || action.URL != "https://example.invalid/wasm-fixture" {
		t.Fatalf("unexpected wasm action: %#v", action)
	}
}

func TestTokenProtectsAPI(t *testing.T) {
	h, err := New(t.TempDir()+"/config.json", os.DirFS("../../cmd/vibedeckd/web"), "test-token")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d", w.Code)
	}
}

func TestNormalizeMigratesPhysicalActionToPluginInstance(t *testing.T) {
	config := types.Config{Bindings: []types.Binding{{Control: "key", Index: 1, Event: "press", Action: types.Action{Kind: "command", Command: "echo hello"}}}}
	if !normalizeConfig(&config) {
		t.Fatal("expected migration")
	}
	binding := config.Bindings[0]
	if binding.Page != "home" || binding.Plugin != "vibedeck.command" || binding.Event != "" || binding.Action.Kind != "" || binding.Settings["command"] != "echo hello" {
		t.Fatalf("unexpected migrated binding: %#v", binding)
	}
	if err := config.Validate(); err != nil {
		t.Fatalf("migrated config should validate: %v", err)
	}
}

func TestStockWatchlistRefreshesPageScopedFeedback(t *testing.T) {
	h, err := New(t.TempDir()+"/config.json", os.DirFS("../../cmd/vibedeckd/web"), "")
	if err != nil {
		t.Fatal(err)
	}
	h.finnhubBaseURL = "https://quotes.example.test"
	h.httpClient = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("symbol") != "AAPL" || r.URL.Query().Get("token") != "secret" {
			t.Fatalf("unexpected quote request: %s", r.URL.String())
		}
		body := `{"c":210.12,"d":1.21,"dp":0.58}`
		if r.URL.Path == "/stock/candle" {
			body = `{"s":"ok","c":[205.1,207.4,206.8,210.12]}`
		} else if r.URL.Path == "/stock/insider-sentiment" {
			body = `{"data":[{"year":2026,"month":7,"mspr":12.4}]}`
		} else if r.URL.Path != "/quote" {
			t.Fatalf("unexpected provider endpoint: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	h.secrets["finnhubApiKey"] = "secret"
	h.refreshStockBinding(types.Binding{Page: "markets", Control: "key", Index: 0, Plugin: "vibedeck.stock-watchlist", Settings: map[string]any{"ticker": "AAPL", "refreshSeconds": float64(60)}})

	h.mu.RLock()
	feedback := h.feedback["markets:key:0"]
	h.mu.RUnlock()
	if feedback.Label != "AAPL\n210.12\n+0.58%" || feedback.Color != "#182b20" || feedback.Display == nil || len(feedback.Display.Sparkline) != 4 || feedback.Display.Tertiary != "INSIDER +12.4" {
		t.Fatalf("unexpected feedback: %#v", feedback)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStockCredentialEndpointDoesNotExposeKey(t *testing.T) {
	h, err := New(t.TempDir()+"/config.json", os.DirFS("../../cmd/vibedeckd/web"), "test-token")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"apiKey":"secret"}`
	r := httptest.NewRequest(http.MethodPut, "/api/v1/plugins/stocks/credential", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("credential response %d: %s", w.Code, w.Body.String())
	}
	r = httptest.NewRequest(http.MethodGet, "/api/v1/plugins/stocks", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var response map[string]any
	if err := json.NewDecoder(w.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response["credentialConfigured"] != true || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("credential leaked or missing: %s", w.Body.String())
	}
}

func TestCodexQuotaFeedbackShowsWindowsResetAndBurnRate(t *testing.T) {
	now := time.Date(2026, time.September, 22, 12, 0, 0, 0, time.UTC)
	weeklyMinutes := int64(7 * 24 * 60)
	fiveHourMinutes := int64(5 * 60)
	weeklyReset := now.Add(5 * 24 * time.Hour).Unix()
	fiveHourReset := now.Add(4 * time.Hour).Unix()
	allowed := true
	response := codexRateLimitsResponse{
		OrdinaryUsageAllowed: &allowed,
		RateLimitsByLimitID: map[string]codexRateLimitSnapshot{
			"codex": {
				Primary:   &codexRateLimitWindow{UsedPercent: 20, WindowDurationMins: &fiveHourMinutes, ResetsAt: &fiveHourReset},
				Secondary: &codexRateLimitWindow{UsedPercent: 72, WindowDurationMins: &weeklyMinutes, ResetsAt: &weeklyReset},
			},
		},
		ResetCredits: &codexRateLimitResetCredits{AvailableCount: 3},
	}
	binding := types.Binding{Page: "ops", Control: "key", Index: 2}
	feedback, err := codexQuotaFeedback(binding, response, now)
	if err != nil {
		t.Fatal(err)
	}
	if feedback.Page != "ops" || feedback.Control != "key" || feedback.Index != 2 {
		t.Fatalf("feedback lost binding scope: %#v", feedback)
	}
	if !strings.Contains(feedback.Label, "5H 20% · WEEK 72%") {
		t.Fatalf("feedback omitted quota windows: %q", feedback.Label)
	}
	if feedback.Display == nil || feedback.Display.Primary != "72%" || feedback.Display.Secondary != "WEEK USED" || feedback.Display.Progress != 72 {
		t.Fatalf("unexpected quota display: %#v", feedback.Display)
	}
	if !strings.Contains(feedback.Display.Tertiary, "5d 0h reset") || !strings.Contains(feedback.Display.Tertiary, "36%/d") || !strings.Contains(feedback.Display.Tertiary, "3R") {
		t.Fatalf("missing reset, burn rate, or reset credits: %q", feedback.Display.Tertiary)
	}
}

func TestCodexQuotaFeedbackHonorsBackendUsageBlock(t *testing.T) {
	now := time.Date(2026, time.September, 22, 12, 0, 0, 0, time.UTC)
	duration := int64(60)
	reset := now.Add(time.Hour).Unix()
	allowed := false
	response := codexRateLimitsResponse{
		OrdinaryUsageAllowed: &allowed,
		RateLimits:           codexRateLimitSnapshot{Primary: &codexRateLimitWindow{UsedPercent: 10, WindowDurationMins: &duration, ResetsAt: &reset}},
	}
	feedback, err := codexQuotaFeedback(types.Binding{Control: "dial"}, response, now)
	if err != nil {
		t.Fatal(err)
	}
	if feedback.Color != "#321b22" || feedback.Display == nil || feedback.Display.Trend != "down" {
		t.Fatalf("backend usage block should render as unavailable: %#v", feedback)
	}
}

func TestWorldClockCyclesPacificEasternAndZulu(t *testing.T) {
	h := &Server{clockZones: map[string]int{}, feedback: map[string]types.Feedback{}}
	binding := types.Binding{Page: "home", Control: "dial", Index: 0, Plugin: "vibedeck.world-clock"}
	now := time.Date(2026, time.September, 22, 23, 5, 0, 0, time.UTC)

	pacific := h.clockFeedback(binding, now)
	if pacific.Display == nil || pacific.Display.Title != "PDT" || pacific.Display.Primary != "4:05:00 PM" || pacific.Display.Secondary != "Tue Sep 22" {
		t.Fatalf("unexpected Pacific clock: %#v", pacific)
	}

	h.rotateClock(binding, types.Event{Data: map[string]any{"delta": float64(1)}})
	eastern := h.clockFeedback(binding, now)
	if eastern.Display == nil || eastern.Display.Title != "EDT" || eastern.Display.Primary != "7:05:00 PM" {
		t.Fatalf("unexpected Eastern clock: %#v", eastern)
	}

	h.rotateClock(binding, types.Event{Data: map[string]any{"delta": float64(1)}})
	zulu := h.clockFeedback(binding, now)
	if zulu.Display == nil || zulu.Display.Title != "ZULU" || zulu.Display.Primary != "11:05:00 PM" {
		t.Fatalf("unexpected Zulu clock: %#v", zulu)
	}

	h.rotateClock(binding, types.Event{Data: map[string]any{"delta": float64(-1)}})
	if got := h.clockFeedback(binding, now).Display.Title; got != "EDT" {
		t.Fatalf("reverse rotation should return to Eastern, got %q", got)
	}
}
