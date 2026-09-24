package server

import (
	"encoding/json"
	"fmt"
	"github.com/gregbuehler/vibedeckd/internal/types"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Server) refreshPrometheus(b types.Binding) {
	s.mu.RLock()
	base, token := s.secrets["prometheusURL"], s.secrets["prometheusToken"]
	s.mu.RUnlock()
	query := stringSetting(b.Settings, "query")
	f := types.Feedback{Page: b.Page, Control: b.Control, Index: b.Index}
	if base == "" || query == "" {
		f.Label = "Prometheus\nNot configured"
		f.Color = "#5b3a20"
		s.setFeedback(f)
		return
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/query?query="+url.QueryEscape(query), nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := s.httpClient.Do(req)
	if err != nil || response.StatusCode != 200 {
		if response != nil {
			response.Body.Close()
		}
		f.Label = "Prometheus\nUnavailable"
		f.Color = "#5b3a20"
		s.setFeedback(f)
		return
	}
	defer response.Body.Close()
	var payload struct {
		Data struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.NewDecoder(response.Body).Decode(&payload) != nil || len(payload.Data.Result) == 0 {
		f.Label = "Prometheus\nNo data"
		f.Color = "#2c3440"
		s.setFeedback(f)
		return
	}
	value := fmt.Sprint(payload.Data.Result[0].Value[1])
	f.Label = query + "\n" + value
	f.Color = "#182b20"
	s.setFeedback(f)
}

func (s *Server) prometheusLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, b := range bindings {
			if b.Plugin == "vibedeck.prometheus" && s.prometheusDue(b) {
				s.refreshPrometheus(b)
			}
		}
	}
}
func (s *Server) prometheusDue(b types.Binding) bool {
	key := b.Page + ":" + b.Control + fmt.Sprint(":", b.Index)
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.prometheusLast[key]) < 30*time.Second {
		return false
	}
	s.prometheusLast[key] = time.Now()
	return true
}

func (s *Server) prometheusHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		url, configured := s.secrets["prometheusURL"], s.secrets["prometheusToken"] != ""
		s.mu.RUnlock()
		s.json(w, http.StatusOK, map[string]any{"baseURL": url, "credentialConfigured": configured})
	case http.MethodPut:
		var body struct {
			BaseURL string `json:"baseURL"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || !strings.HasPrefix(strings.TrimSpace(body.BaseURL), "http") {
			http.Error(w, "baseURL must be an http(s) URL", 400)
			return
		}
		s.mu.Lock()
		s.secrets["prometheusURL"] = strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
		err := s.saveSecretsLocked()
		s.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func (s *Server) prometheusCredentialHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "invalid credential", 400)
		return
	}
	s.mu.Lock()
	if token := strings.TrimSpace(body.Token); token == "" {
		delete(s.secrets, "prometheusToken")
	} else {
		s.secrets["prometheusToken"] = token
	}
	err := s.saveSecretsLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.json(w, 200, map[string]bool{"configured": strings.TrimSpace(body.Token) != ""})
}
