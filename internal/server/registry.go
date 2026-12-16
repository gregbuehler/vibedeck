package server

import (
	"net/http"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

func builtinPlugins() []types.BuiltinPluginDefinition {
	return []types.BuiltinPluginDefinition{
		{ID: "vibedeck.stock-watchlist", Name: "Stock Watchlist", Description: "Live quote, insider signal, and trend display.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "ticker", Label: "Ticker", Type: "string", Required: true}, {Key: "refreshSeconds", Label: "Refresh seconds", Type: "number", Default: 60}, {Key: "showInsider", Label: "Show insider sentiment", Type: "boolean", Default: true}}},
		{ID: "vibedeck.home-assistant", Name: "Home Assistant entity", Description: "State display and safe entity actions.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "entity", Label: "Entity ID", Type: "entity", Required: true}}},
		{ID: "vibedeck.prometheus", Name: "Prometheus metric", Description: "PromQL metric display.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "query", Label: "PromQL query", Type: "string", Required: true}}},
		{ID: "vibedeck.codex-quota", Name: "Codex Quota", Description: "Live Codex quota, reset time, and estimated burn rate from the logged-in Codex CLI.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "refreshSeconds", Label: "Refresh seconds", Type: "number", Default: 60}}},
		{ID: "vibedeck.world-clock", Name: "World Clock", Description: "Local time display; turn the dial to cycle Pacific, Eastern, and Zulu.", Controls: []string{"dial"}},
		{ID: "vibedeck.weather", Name: "Weather Locations", Description: "Current weather and forecast for Beaverton 97008, Costa Mesa 92626, and Grenada 38901. Turn the dial to cycle locations; press to cycle Now, Today, and Hourly views.", Controls: []string{"dial"}},
		{ID: "vibedeck.diagnostics", Name: "Capture System Diagnostics", Description: "Save a private local archive of recent system, kernel, SSH, network, and VibeDeck diagnostics when pressed.", Controls: []string{"key", "dial", "touchscreen"}},
		{ID: "vibedeck.command", Name: "Run Local Command", Description: "Run a local command on press.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "command", Label: "Command", Type: "string", Required: true}}},
		{ID: "vibedeck.navigate", Name: "Navigate to Page", Description: "Switch the active deck page.", Controls: []string{"key", "dial", "touchscreen"}, Settings: []types.PluginSetting{{Key: "targetPage", Label: "Target page", Type: "page", Required: true}}},
	}
}
func (s *Server) builtinPluginsHandler(w http.ResponseWriter, _ *http.Request) {
	s.json(w, http.StatusOK, builtinPlugins())
}
func (s *Server) pluginHealthHandler(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	secrets := map[string]string{}
	for k, v := range s.secrets {
		secrets[k] = v
	}
	s.mu.RUnlock()
	_, codexErr := findCodexExecutable()
	health := []types.PluginHealth{{ID: "vibedeck.stock-watchlist", Ready: secrets["finnhubApiKey"] != "", Message: "Finnhub key required"}, {ID: "vibedeck.home-assistant", Ready: secrets["homeAssistantURL"] != "" && secrets["homeAssistantToken"] != "", Message: "Home Assistant URL and token required"}, {ID: "vibedeck.prometheus", Ready: secrets["prometheusURL"] != "", Message: "Prometheus URL required"}, {ID: "vibedeck.codex-quota", Ready: codexErr == nil, Message: "Codex CLI and ChatGPT login required"}, {ID: "vibedeck.diagnostics", Ready: true, Message: "Press a bound control to save a diagnostic archive"}, {ID: "vibedeck.weather", Ready: true, Message: "Open-Meteo weather and forecast; internet access required"}}
	s.json(w, http.StatusOK, health)
}
