package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

// StartPlugins starts trusted, daemon-provided plugins. Package-supplied WASM
// remains sandboxed; it cannot use this network access.
func (s *Server) StartPlugins() {
	s.mu.RLock()
	config := s.config
	s.mu.RUnlock()
	go s.renderPluginBindings(config)
	go s.stockLoop()
	go s.homeAssistantLoop()
	go s.prometheusLoop()
	go s.codexQuotaLoop()
	go s.clockLoop()
	go s.weatherLoop()
}

// renderPluginBindings asks each trusted plugin for its initial presentation.
// Dynamic plugins subsequently replace it with live feedback. The binding never
// contributes a label, color, or other visual content.
func (s *Server) renderPluginBindings(config types.Config) {
	for _, binding := range config.Bindings {
		if binding.Plugin == "" {
			continue
		}
		feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index}
		switch binding.Plugin {
		case "vibedeck.stock-watchlist":
			ticker := strings.ToUpper(stringSetting(binding.Settings, "ticker"))
			view := stringSetting(binding.Settings, "display")
			if view == "insider-sentiment" {
				feedback.Label = ticker + "\nInsiders\nLoading..."
				feedback.Display = &types.Display{Kind: "insider-sentiment", Title: ticker, Primary: "Loading...", Trend: "flat"}
			} else {
				feedback.Label = ticker + "\nLoading..."
				feedback.Display = &types.Display{Kind: "stock", Title: ticker, Primary: "Loading...", Trend: "flat"}
			}
			feedback.Value, feedback.Color = feedback.Label, "#2c3440"
			s.setFeedback(feedback)
			go s.refreshStockBinding(binding)
		case "vibedeck.command":
			feedback.Label, feedback.Value, feedback.Color = "Run\nCommand", "Run\nCommand", "#2c3440"
			s.setFeedback(feedback)
		case "vibedeck.navigate":
			target := stringSetting(binding.Settings, "targetPage")
			for _, page := range config.Pages {
				if page.ID == target {
					target = page.Name
					break
				}
			}
			feedback.Label, feedback.Value, feedback.Color = "Go to\n"+target, "Go to\n"+target, "#2c3440"
			s.setFeedback(feedback)
		case "vibedeck.codex-quota":
			feedback.Label, feedback.Value, feedback.Color = "CODEX\nLoading quota...", "CODEX\nLoading quota...", "#2c3440"
			feedback.Display = &types.Display{Kind: "quota", Title: "CODEX", Primary: "...", Secondary: "LOADING"}
			s.setFeedback(feedback)
			go s.refreshCodexQuota(binding)
		case "vibedeck.world-clock":
			s.setFeedback(s.clockFeedback(binding, time.Now()))
		case "vibedeck.weather":
			s.setFeedback(s.weatherFeedback(binding))
			go s.refreshWeatherBinding(binding)
		case "vibedeck.diagnostics":
			feedback.Label, feedback.Value, feedback.Color = "System\nDiagnostics", "System\nDiagnostics", "#2c3440"
			feedback.Display = &types.Display{Kind: "status", Title: "SYSTEM DIAGNOSTICS", Primary: "READY", Secondary: "PRESS TO CAPTURE"}
			s.setFeedback(feedback)
		}
	}
}

func (s *Server) stocksHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	configured := s.secrets["finnhubApiKey"] != ""
	s.mu.RUnlock()
	s.json(w, http.StatusOK, map[string]any{"id": "vibedeck.stock-watchlist", "credentialConfigured": configured})
}

func (s *Server) stockCredentialHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIKey string `json:"apiKey"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "invalid credential", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if key := strings.TrimSpace(body.APIKey); key == "" {
		delete(s.secrets, "finnhubApiKey")
	} else {
		s.secrets["finnhubApiKey"] = key
	}
	err := s.saveSecretsLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"configured": strings.TrimSpace(body.APIKey) != ""})
}

func (s *Server) stockLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, binding := range bindings {
			if binding.Plugin != "vibedeck.stock-watchlist" || !s.stockRefreshDue(binding) {
				continue
			}
			s.refreshStockBinding(binding)
		}
	}
}

func (s *Server) stockRefreshDue(binding types.Binding) bool {
	refresh := intSetting(binding.Settings, "refreshSeconds")
	key := stockBindingKey(binding)
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.stockLast[key]) < time.Duration(refresh)*time.Second {
		return false
	}
	s.stockLast[key] = time.Now()
	return true
}

func (s *Server) refreshStockBinding(binding types.Binding) {
	s.mu.RLock()
	key := s.secrets["finnhubApiKey"]
	s.mu.RUnlock()
	if key == "" {
		ticker := strings.ToUpper(stringSetting(binding.Settings, "ticker"))
		feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index, Label: ticker + "\nNo API key", Color: "#5b3a20", Display: &types.Display{Kind: "stock", Title: ticker, Primary: "No API key", Trend: "flat"}}
		feedback.Value = feedback.Label
		s.setFeedback(feedback)
		s.record("plugin", "Stock Watchlist needs a Finnhub API key", boolPtr(false))
		return
	}
	ticker := strings.ToUpper(stringSetting(binding.Settings, "ticker"))
	if stringSetting(binding.Settings, "display") == "insider-sentiment" {
		s.refreshInsiderSentiment(binding, ticker, key)
		return
	}
	feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index}
	quote, err := s.finnhubQuote(ticker, key)
	if err != nil {
		feedback.Label = ticker + "\nUnavailable"
		feedback.Value = feedback.Label
		feedback.Color = "#5b3a20"
		s.setFeedback(feedback)
		s.record("plugin", "Stock Watchlist "+ticker+": "+err.Error(), boolPtr(false))
		return
	}
	s.recordStockSample(ticker, quote.PreviousClose, quote.Current)
	feedback.Label = fmt.Sprintf("%s\n%.2f\n%+.2f%%", ticker, quote.Current, quote.Percent)
	feedback.Value = feedback.Label
	trend := "flat"
	switch {
	case quote.Change > 0:
		feedback.Color, trend = "#182b20", "up"
	case quote.Change < 0:
		feedback.Color, trend = "#321b22", "down"
	default:
		feedback.Color = "#2c3440"
	}
	display := &types.Display{Kind: "stock", Title: ticker, Primary: fmt.Sprintf("%.2f", quote.Current), Secondary: fmt.Sprintf("%+.2f%%", quote.Percent), Trend: trend, Sparkline: s.stockSparkline(ticker, key)}
	if boolSetting(binding.Settings, "showInsider", true) {
		if sentiment, ok := s.stockInsiderSentiment(ticker, key); ok {
			display.Tertiary = "INSIDER " + fmt.Sprintf("%+.1f", sentiment.MSPR)
			if sentiment.MSPR > 0 {
				display.TertiaryTrend = "up"
			} else if sentiment.MSPR < 0 {
				display.TertiaryTrend = "down"
			} else {
				display.TertiaryTrend = "flat"
			}
		}
	}
	feedback.Display = display
	s.setFeedback(feedback)
	s.record("plugin", "Stock Watchlist refreshed "+ticker, boolPtr(true))
}

func (s *Server) refreshInsiderSentiment(binding types.Binding, ticker, key string) {
	feedback := types.Feedback{Page: binding.Page, Control: binding.Control, Index: binding.Index}
	sentiment, err := s.finnhubInsiderSentiment(ticker, key)
	if err != nil {
		feedback.Label, feedback.Value, feedback.Color = ticker+"\nNo sentiment data", ticker+"\nNo sentiment data", "#5b3a20"
		s.setFeedback(feedback)
		s.record("plugin", "Insider sentiment "+ticker+": "+err.Error(), boolPtr(false))
		return
	}
	trend, color := "flat", "#2c3440"
	if sentiment.MSPR > 0 {
		trend, color = "up", "#182b20"
	} else if sentiment.MSPR < 0 {
		trend, color = "down", "#321b22"
	}
	primary := fmt.Sprintf("%+.1f", sentiment.MSPR)
	feedback.Label = ticker + "\n" + primary + " MSPR"
	feedback.Value, feedback.Color = feedback.Label, color
	feedback.Display = &types.Display{Kind: "insider-sentiment", Title: ticker, Primary: primary, Secondary: "INSIDER MSPR", Trend: trend}
	s.setFeedback(feedback)
	s.record("plugin", "Insider sentiment refreshed "+ticker, boolPtr(true))
}

// stockSparkline caches a 5-day daily-close series for fifteen minutes. Quote
// refreshes remain independent, so adding a sparkline does not multiply the
// provider calls made by each control.
func (s *Server) stockSparkline(ticker, key string) []float64 {
	s.mu.RLock()
	cached := append([]float64(nil), s.stockHistory[ticker]...)
	samples := append([]float64(nil), s.stockSamples[ticker]...)
	at := s.stockHistoryAt[ticker]
	s.mu.RUnlock()
	if time.Since(at) < 15*time.Minute {
		if len(cached) > 0 {
			return cached
		}
		return samples
	}
	series, err := s.finnhubCandles(ticker, key)
	if err != nil {
		s.mu.Lock()
		s.stockHistoryAt[ticker] = time.Now()
		s.mu.Unlock()
		return samples
	}
	s.mu.Lock()
	s.stockHistory[ticker], s.stockHistoryAt[ticker] = series, time.Now()
	s.mu.Unlock()
	return series
}

func (s *Server) recordStockSample(ticker string, previous, current float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	samples := s.stockSamples[ticker]
	if len(samples) == 0 && previous != 0 && previous != current {
		samples = append(samples, previous)
	}
	samples = append(samples, current)
	if len(samples) > 12 {
		samples = samples[len(samples)-12:]
	}
	s.stockSamples[ticker] = samples
}

func (s *Server) stockInsiderSentiment(ticker, key string) (insiderSentiment, bool) {
	s.mu.RLock()
	cached, ok := s.stockSentiment[ticker]
	at := s.stockSentimentAt[ticker]
	s.mu.RUnlock()
	if ok && time.Since(at) < 6*time.Hour {
		return cached, true
	}
	sentiment, err := s.finnhubInsiderSentiment(ticker, key)
	if err != nil {
		return insiderSentiment{}, false
	}
	s.mu.Lock()
	s.stockSentiment[ticker], s.stockSentimentAt[ticker] = sentiment, time.Now()
	s.mu.Unlock()
	return sentiment, true
}

func stockBindingKey(binding types.Binding) string {
	return binding.Page + ":" + binding.Control + fmt.Sprint(":", binding.Index)
}
func intSetting(settings map[string]any, key string) int {
	value, _ := settings[key].(float64)
	return int(value)
}
func boolSetting(settings map[string]any, key string, fallback bool) bool {
	value, ok := settings[key].(bool)
	if !ok {
		return fallback
	}
	return value
}

type finnhubQuote struct {
	Current       float64 `json:"c"`
	Change        float64 `json:"d"`
	Percent       float64 `json:"dp"`
	PreviousClose float64 `json:"pc"`
}

func (s *Server) finnhubQuote(symbol, key string) (finnhubQuote, error) {
	endpoint := strings.TrimRight(s.finnhubBaseURL, "/") + "/quote?symbol=" + url.QueryEscape(symbol) + "&token=" + url.QueryEscape(key)
	client := s.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return finnhubQuote{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return finnhubQuote{}, fmt.Errorf("provider returned %s", response.Status)
	}
	var quote finnhubQuote
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&quote); err != nil {
		return finnhubQuote{}, fmt.Errorf("decode provider response: %w", err)
	}
	if quote.Current == 0 {
		return finnhubQuote{}, fmt.Errorf("provider returned no quote")
	}
	return quote, nil
}

func (s *Server) finnhubCandles(symbol, key string) ([]float64, error) {
	now := time.Now().UTC()
	endpoint := strings.TrimRight(s.finnhubBaseURL, "/") + "/stock/candle?symbol=" + url.QueryEscape(symbol) + "&resolution=D&from=" + fmt.Sprint(now.AddDate(0, 0, -9).Unix()) + "&to=" + fmt.Sprint(now.Unix()) + "&token=" + url.QueryEscape(key)
	client := s.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("provider returned %s", response.Status)
	}
	var candles struct {
		Status string    `json:"s"`
		Close  []float64 `json:"c"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&candles); err != nil {
		return nil, fmt.Errorf("decode candle response: %w", err)
	}
	if candles.Status != "ok" || len(candles.Close) < 2 {
		return nil, fmt.Errorf("provider returned no candle data")
	}
	if len(candles.Close) > 12 {
		candles.Close = candles.Close[len(candles.Close)-12:]
	}
	return candles.Close, nil
}

type insiderSentiment struct {
	Year  int
	Month int
	MSPR  float64
}

func (s *Server) finnhubInsiderSentiment(symbol, key string) (insiderSentiment, error) {
	now := time.Now().UTC()
	endpoint := strings.TrimRight(s.finnhubBaseURL, "/") + "/stock/insider-sentiment?symbol=" + url.QueryEscape(symbol) + "&from=" + url.QueryEscape(now.AddDate(0, -6, 0).Format("2006-01-02")) + "&to=" + url.QueryEscape(now.Format("2006-01-02")) + "&token=" + url.QueryEscape(key)
	client := s.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return insiderSentiment{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return insiderSentiment{}, fmt.Errorf("provider returned %s", response.Status)
	}
	var payload struct {
		Data []insiderSentiment `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return insiderSentiment{}, fmt.Errorf("decode insider sentiment response: %w", err)
	}
	if len(payload.Data) == 0 {
		return insiderSentiment{}, fmt.Errorf("provider returned no insider sentiment")
	}
	latest := payload.Data[0]
	for _, item := range payload.Data[1:] {
		if item.Year > latest.Year || (item.Year == latest.Year && item.Month > latest.Month) {
			latest = item
		}
	}
	return latest, nil
}

func (s *Server) loadSecrets() error {
	b, err := os.ReadFile(s.secretsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &s.secrets); err != nil {
		return fmt.Errorf("parse secrets: %w", err)
	}
	return nil
}

func (s *Server) saveSecretsLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.secretsPath), 0750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.secrets, "", "  ")
	if err != nil {
		return err
	}
	temp := s.secretsPath + ".tmp"
	if err := os.WriteFile(temp, b, 0600); err != nil {
		return err
	}
	return os.Rename(temp, s.secretsPath)
}

func boolPtr(value bool) *bool { return &value }
