package server

import (
	"encoding/json"
	"fmt"
	"github.com/gregbuehler/vibedeckd/internal/types"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *Server) homeAssistantLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, b := range bindings {
			if b.Plugin == "vibedeck.home-assistant" && s.homeDue(b) {
				s.refreshHomeAssistant(b)
			}
		}
	}
}
func (s *Server) homeDue(b types.Binding) bool {
	key := b.Page + ":" + b.Control + fmt.Sprint(":", b.Index)
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.homeAssistantLast[key]) < 30*time.Second {
		return false
	}
	s.homeAssistantLast[key] = time.Now()
	return true
}
func (s *Server) refreshHomeAssistant(b types.Binding) {
	s.mu.RLock()
	base, token := s.secrets["homeAssistantURL"], s.secrets["homeAssistantToken"]
	s.mu.RUnlock()
	entity := stringSetting(b.Settings, "entity")
	f := types.Feedback{Page: b.Page, Control: b.Control, Index: b.Index}
	if base == "" || token == "" || entity == "" {
		f.Label = "Home Assistant\nNot configured"
		f.Color = "#5b3a20"
		s.setFeedback(f)
		return
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/api/states/"+entity, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := s.httpClient.Do(req)
	if err != nil || response.StatusCode != 200 {
		if response != nil {
			response.Body.Close()
		}
		f.Label = "Home Assistant\nUnavailable"
		f.Color = "#5b3a20"
		s.setFeedback(f)
		return
	}
	defer response.Body.Close()
	var state struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if json.NewDecoder(response.Body).Decode(&state) != nil {
		return
	}
	name, _ := state.Attributes["friendly_name"].(string)
	if name == "" {
		name = entity
	}
	f.Label = name + "\n" + state.State
	if state.State == "on" {
		f.Color = "#182b20"
	} else {
		f.Color = "#2c3440"
	}
	s.setFeedback(f)
}
func (s *Server) homeAssistantPress(b types.Binding) {
	domain := strings.Split(stringSetting(b.Settings, "entity"), ".")[0]
	if domain == "lock" {
		s.setFeedback(types.Feedback{Page: b.Page, Control: b.Control, Index: b.Index, Label: "Lock\nHold to unlock", Color: "#5b3a20"})
		return
	}
	service := "toggle"
	if domain == "scene" || domain == "script" || domain == "button" {
		service = "turn_on"
	}
	s.homeAssistantService(b, service)
}
func (s *Server) homeAssistantHold(b types.Binding) {
	if strings.Split(stringSetting(b.Settings, "entity"), ".")[0] == "lock" {
		s.homeAssistantService(b, "unlock")
	}
}
func (s *Server) homeAssistantService(b types.Binding, service string) {
	s.mu.RLock()
	base, token := s.secrets["homeAssistantURL"], s.secrets["homeAssistantToken"]
	s.mu.RUnlock()
	entity := stringSetting(b.Settings, "entity")
	domain := strings.Split(entity, ".")[0]
	if base == "" || token == "" || entity == "" {
		return
	}
	body := strings.NewReader(`{"entity_id":"` + entity + `"}`)
	req, _ := http.NewRequest(http.MethodPost, base+"/api/services/"+domain+"/"+service, body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response, err := s.httpClient.Do(req)
	if response != nil {
		response.Body.Close()
	}
	if err == nil {
		s.refreshHomeAssistant(b)
	}
}

func (s *Server) homeAssistantHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		url, configured := s.secrets["homeAssistantURL"], s.secrets["homeAssistantToken"] != ""
		s.mu.RUnlock()
		s.json(w, http.StatusOK, map[string]any{"baseURL": url, "credentialConfigured": configured})
	case http.MethodPut:
		var body struct {
			BaseURL string `json:"baseURL"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || !strings.HasPrefix(strings.TrimSpace(body.BaseURL), "https://") {
			http.Error(w, "baseURL must be an https URL", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.secrets["homeAssistantURL"] = strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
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

func (s *Server) homeAssistantCredentialHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		http.Error(w, "invalid credential", 400)
		return
	}
	s.mu.Lock()
	if token := strings.TrimSpace(body.Token); token == "" {
		delete(s.secrets, "homeAssistantToken")
	} else {
		s.secrets["homeAssistantToken"] = token
	}
	err := s.saveSecretsLocked()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.json(w, http.StatusOK, map[string]bool{"configured": strings.TrimSpace(body.Token) != ""})
}

func (s *Server) homeAssistantEntitiesHandler(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	base, token := s.secrets["homeAssistantURL"], s.secrets["homeAssistantToken"]
	s.mu.RUnlock()
	if base == "" || token == "" {
		http.Error(w, "Home Assistant is not configured", http.StatusBadRequest)
		return
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/api/states", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := s.httpClient.Do(req)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		http.Error(w, "Home Assistant returned "+response.Status, 502)
		return
	}
	var states []struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&states); err != nil {
		http.Error(w, "decode states: "+err.Error(), 502)
		return
	}
	out := make([]map[string]string, 0, len(states))
	for _, state := range states {
		name, _ := state.Attributes["friendly_name"].(string)
		out = append(out, map[string]string{"entityID": state.EntityID, "name": name, "state": state.State})
	}
	s.json(w, http.StatusOK, out)
}
