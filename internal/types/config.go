package types

import "fmt"
import "time"

type Config struct {
	Bindings   []Binding `json:"bindings"`
	Brightness int       `json:"brightness"`
	Pages      []Page    `json:"pages"`
	ActivePage string    `json:"activePage"`
}
type Page struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Binding struct {
	Page      string         `json:"page"`
	Control   string         `json:"control"`
	Index     int            `json:"index"`
	Event     string         `json:"event,omitempty"`
	Label     string         `json:"label,omitempty"`
	Color     string         `json:"color,omitempty"`
	FontSize  int            `json:"fontSize,omitempty"`
	TextAlign string         `json:"textAlign,omitempty"`
	Plugin    string         `json:"plugin,omitempty"`
	Settings  map[string]any `json:"settings,omitempty"`
	// Event and Action remain only for legacy webhook bindings and migration of
	// pre-plugin physical bindings. New physical bindings use Plugin + Settings.
	Action Action `json:"action"`
}
type Action struct {
	Kind            string            `json:"kind"`
	Command         string            `json:"command,omitempty"`
	URL             string            `json:"url,omitempty"`
	Service         string            `json:"service,omitempty"`
	Verb            string            `json:"verb,omitempty"`
	Method          string            `json:"method,omitempty"`
	Body            string            `json:"body,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	Steps           []Action          `json:"steps,omitempty"`
	ContinueOnError bool              `json:"continueOnError,omitempty"`
	Host            string            `json:"host,omitempty"`
	User            string            `json:"user,omitempty"`
	Port            int               `json:"port,omitempty"`
	Extension       string            `json:"extension,omitempty"`
	ExtensionAction string            `json:"extensionAction,omitempty"`
	Settings        map[string]any    `json:"settings,omitempty"`
	Feedback        *Feedback         `json:"feedback,omitempty"`
	Client          string            `json:"client,omitempty"`
	Capability      string            `json:"capability,omitempty"`
	Operation       string            `json:"operation,omitempty"`
	TargetPage      string            `json:"targetPage,omitempty"`
}
type Feedback struct {
	Page    string   `json:"page,omitempty"`
	Control string   `json:"control"`
	Index   int      `json:"index"`
	Label   string   `json:"label,omitempty"`
	Value   string   `json:"value,omitempty"`
	Color   string   `json:"color,omitempty"`
	Display *Display `json:"display,omitempty"`
}

// Display is plugin-provided semantic content. Device adapters decide how to
// lay it out for their available pixels and fonts.
type Display struct {
	Kind          string    `json:"kind"`
	Icon          string    `json:"icon,omitempty"`
	Mode          string    `json:"mode,omitempty"`
	Title         string    `json:"title,omitempty"`
	Primary       string    `json:"primary,omitempty"`
	Secondary     string    `json:"secondary,omitempty"`
	Tertiary      string    `json:"tertiary,omitempty"`
	TertiaryTrend string    `json:"tertiaryTrend,omitempty"`
	Trend         string    `json:"trend,omitempty"`
	Sparkline     []float64 `json:"sparkline,omitempty"`
	ChartLabels   []string  `json:"chartLabels,omitempty"`
	Progress      int       `json:"progress,omitempty"`
}

type Event struct {
	Control string         `json:"control"`
	Index   int            `json:"index"`
	Event   string         `json:"event"`
	Data    map[string]any `json:"data,omitempty"`
}
type Activity struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
	OK      *bool     `json:"ok,omitempty"`
}

type Plugin struct {
	Format        string         `json:"format,omitempty"`
	UUID          string         `json:"uuid"`
	Name          string         `json:"name"`
	Version       string         `json:"version"`
	CodePath      string         `json:"codePath"`
	Actions       []PluginAction `json:"actions"`
	OS            []PluginOS     `json:"os"`
	Compatibility string         `json:"compatibility"`
	Connected     bool           `json:"connected"`
	Runtime       *PluginRuntime `json:"runtime,omitempty"`
}

// BuiltinPluginDefinition describes a trusted daemon plugin for configurators
// and other clients. It is intentionally separate from uploaded package
// manifests: built-ins may own polling, credentials, and device feedback.
type BuiltinPluginDefinition struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Controls    []string        `json:"controls"`
	Settings    []PluginSetting `json:"settings"`
}
type PluginSetting struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Default  any      `json:"default,omitempty"`
	Options  []string `json:"options,omitempty"`
}
type PluginHealth struct {
	ID      string `json:"id"`
	Ready   bool   `json:"ready"`
	Message string `json:"message"`
}
type PluginRuntime struct {
	Kind       string `json:"kind"`
	Module     string `json:"module"`
	Entrypoint string `json:"entrypoint"`
}
type PluginAction struct {
	ID          string         `json:"id,omitempty"`
	UUID        string         `json:"uuid"`
	Name        string         `json:"name"`
	Controls    []string       `json:"controls,omitempty"`
	Controllers []string       `json:"controllers,omitempty"`
	Handler     Action         `json:"handler,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
}
type PluginOS struct {
	Platform       string `json:"platform"`
	MinimumVersion string `json:"minimumVersion,omitempty"`
}
type Client struct {
	ID           string       `json:"id"`
	DisplayName  string       `json:"displayName"`
	Platform     string       `json:"platform"`
	Capabilities []Capability `json:"capabilities"`
}
type Capability struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Unit     string `json:"unit,omitempty"`
	Writable bool   `json:"writable"`
}

func DefaultConfig() Config {
	return Config{Brightness: 65, Pages: []Page{{ID: "home", Name: "Home"}}, ActivePage: "home", Bindings: []Binding{{Page: "home", Control: "key", Index: 0, Plugin: "vibedeck.command", Settings: map[string]any{"command": "logger -t vibedeckd 'key 1 pressed'"}}, {Page: "home", Control: "webhook", Index: 0, Event: "deploy-complete", Action: Action{Kind: "command", Command: "logger -t vibedeckd 'deploy completed'"}}}}
}
func (c Config) Validate() error {
	if c.Brightness < 0 || c.Brightness > 100 {
		return fmt.Errorf("brightness must be between 0 and 100")
	}
	pages := map[string]bool{}
	for _, page := range c.Pages {
		if page.ID == "" || page.Name == "" || pages[page.ID] {
			return fmt.Errorf("pages need unique ids and names")
		}
		pages[page.ID] = true
	}
	if len(pages) == 0 || !pages[c.ActivePage] {
		return fmt.Errorf("activePage must name an existing page")
	}
	physical := map[string]bool{"key": true, "dial": true, "touchscreen": true}
	occupied := map[string]bool{}
	for i, b := range c.Bindings {
		if !pages[b.Page] {
			return fmt.Errorf("binding %d has an unknown page", i)
		}
		if b.Control == "" {
			return fmt.Errorf("binding %d needs a control", i)
		}
		if physical[b.Control] {
			if b.Plugin == "" {
				return fmt.Errorf("binding %d needs a plugin", i)
			}
			key := b.Page + ":" + b.Control + fmt.Sprint(":", b.Index)
			if occupied[key] {
				return fmt.Errorf("binding %d duplicates a physical control", i)
			}
			occupied[key] = true
			if err := validatePluginBinding(b); err != nil {
				return fmt.Errorf("binding %d: %w", i, err)
			}
			continue
		}
		if b.Event == "" {
			return fmt.Errorf("binding %d needs an event", i)
		}
		if b.Action.Kind != "command" && b.Action.Kind != "webhook" && b.Action.Kind != "systemd" && b.Action.Kind != "http" && b.Action.Kind != "multi" && b.Action.Kind != "ssh" && b.Action.Kind != "extension" && b.Action.Kind != "capability" && b.Action.Kind != "navigate" {
			return fmt.Errorf("binding %d has unsupported action kind", i)
		}
		if b.Action.Kind == "command" && b.Action.Command == "" {
			return fmt.Errorf("binding %d command is empty", i)
		}
		if b.Action.Kind == "webhook" && b.Action.URL == "" {
			return fmt.Errorf("binding %d webhook URL is empty", i)
		}
		if b.Action.Kind == "http" && b.Action.URL == "" {
			return fmt.Errorf("binding %d HTTP URL is empty", i)
		}
		if b.Action.Kind == "multi" && len(b.Action.Steps) == 0 {
			return fmt.Errorf("binding %d multi action has no steps", i)
		}
		if b.Action.Kind == "ssh" && (b.Action.Host == "" || b.Action.Command == "") {
			return fmt.Errorf("binding %d SSH host and command are required", i)
		}
		if b.Action.Kind == "systemd" && (b.Action.Service == "" || (b.Action.Verb != "start" && b.Action.Verb != "stop" && b.Action.Verb != "restart" && b.Action.Verb != "status")) {
			return fmt.Errorf("binding %d has invalid systemd action", i)
		}
		if b.Action.Kind == "extension" && (b.Action.Extension == "" || b.Action.ExtensionAction == "") {
			return fmt.Errorf("binding %d extension and extensionAction are required", i)
		}
		if b.Action.Kind == "capability" && (b.Action.Client == "" || b.Action.Capability == "" || b.Action.Operation == "") {
			return fmt.Errorf("binding %d client, capability, and operation are required", i)
		}
		if b.Action.Kind == "navigate" && !pages[b.Action.TargetPage] {
			return fmt.Errorf("binding %d targetPage is unknown", i)
		}
	}
	return nil
}
func validatePluginBinding(b Binding) error {
	switch b.Plugin {
	case "vibedeck.stock-watchlist":
		ticker, _ := b.Settings["ticker"].(string)
		if ticker == "" {
			return fmt.Errorf("Stock Watchlist needs a ticker")
		}
		refresh, ok := b.Settings["refreshSeconds"].(float64)
		if !ok || refresh < 30 || refresh > 3600 || refresh != float64(int(refresh)) {
			return fmt.Errorf("Stock Watchlist refreshSeconds must be an integer from 30 to 3600")
		}
		if display, ok := b.Settings["display"].(string); ok && display != "quote" && display != "insider-sentiment" {
			return fmt.Errorf("Stock Watchlist display must be quote or insider-sentiment")
		}
		if show, exists := b.Settings["showInsider"]; exists {
			if _, ok := show.(bool); !ok {
				return fmt.Errorf("Stock Watchlist showInsider must be true or false")
			}
		}
	case "vibedeck.command":
		if command, _ := b.Settings["command"].(string); command == "" {
			return fmt.Errorf("Command plugin needs a command")
		}
	case "vibedeck.navigate":
		if target, _ := b.Settings["targetPage"].(string); target == "" {
			return fmt.Errorf("Navigate plugin needs a targetPage")
		}
	case "vibedeck.codex-quota":
		refresh, ok := b.Settings["refreshSeconds"].(float64)
		if !ok || refresh < 60 || refresh > 3600 || refresh != float64(int(refresh)) {
			return fmt.Errorf("Codex Quota refreshSeconds must be an integer from 60 to 3600")
		}
	case "vibedeck.diagnostics":
		// This action has no user-provided settings or commands.
	}
	return nil
}
func (b Binding) Matches(e Event) bool {
	if b.Control == "key" || b.Control == "dial" || b.Control == "touchscreen" {
		return b.Control == e.Control && b.Index == e.Index
	}
	return b.Control == e.Control && b.Event == e.Event && (b.Control == "webhook" || b.Index == e.Index)
}
