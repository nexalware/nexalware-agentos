package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"
)

// Tool is one tool the model can call, run by the engine.
//
// Fields:
//
//	Name, Description: What the model sees.
//	Parameters: The JSON Schema of the arguments.
//	Touches: What the tool can touch, for the owner's rules; empty for nothing.
//	Changes: The tool changes something, so each call is written to the action log.
//	AsksFirst: The tool asks the approver before every call, whatever the owner's ask_first says.
//	Asks: What the person is asked to allow when it asks first, in plain words.
//	Needs: What one call needs the person to allow first, from its arguments, e.g. changing files in
//	  another folder; nil when the tool never needs more than it has. An error refuses the call.
//	Timeout: How long one call may take, when longer than the engine's usual limit.
//	Run: Does the work with checked arguments and returns the result as JSON for the model, or an
//	  error in plain words that the model can act on.
//	Server: Its MCP server or driver; empty for built-ins.
//	Original, Summary: Its own name and description there.
//	AlwaysShow: Sent from the start.
//	Title: Its readable name there, when the server gives one.
//	Risk: What its server or driver says it can do; empty for built-ins.
type Tool struct {
	Name        string
	Description string
	Parameters  string
	Touches     string
	Changes     bool
	AsksFirst   bool
	Asks        string
	Needs       func(arguments json.RawMessage) ([]Need, error)
	Timeout     time.Duration
	Run         func(ctx context.Context, arguments json.RawMessage) (string, error)
	Server      string
	Original    string
	Summary     string
	ServerAbout string
	AlwaysShow  bool
	Title       string
	Risk        Risk
}

// Risk is what a server or driver says its tool can do.
type Risk string

// Risks, from the safest; RiskUnknown means it did not say.
const (
	RiskOnlyReads Risk = "only reads"
	RiskChanges   Risk = "changes"
	RiskUnknown   Risk = "unknown"
	RiskDeletes   Risk = "deletes"
)

// builder makes a built-in's tools for one run from the agent's settings for it and the owner's rules.
type builder func(settings json.RawMessage, policy Policy, s *Session) ([]Tool, error)

var builders = map[string]builder{
	"computer":           buildComputer,
	"terminal":           asking(terminalTools),
	"files":              asking(fileTools),
	"web_fetch":          buildWebFetch,
	"web_search":         buildWebSearch,
	"read_site":          buildReadSite,
	"clock":              buildClock,
	"screenshot":         buildDesktop("screenshot"),
	"record_screen":      buildDesktop("record_screen"),
	"clipboard":          buildDesktop("clipboard"),
	"open":               buildDesktop("open"),
	"notify":             buildDesktop("notify"),
	"mouse_and_keyboard": buildMouse,
}

// computerParts are the parts of toolbox.computer, by the name never_use_these_tools uses.
var computerParts = []string{"terminal", "files", "screenshot", "record_screen", "clipboard", "open", "notify", "mouse_and_keyboard",
	"web_fetch", "web_search", "read_site", "clock"}

// computerPart is the part of toolbox.computer a desktop tool belongs to.
func computerPart(tool string) string {
	switch tool {
	case "read_clipboard", "write_clipboard":
		return "clipboard"
	case "click", "type_text", "press_keys":
		return "mouse_and_keyboard"
	}
	return tool
}

// buildComputer makes everything an agent needs to use this computer: commands, files, the screen,
// recordings, clipboard, apps, notifications, mouse and keyboard, the web and the clock, without the
// parts in never_use_these_tools.
func buildComputer(settings json.RawMessage, policy Policy, s *Session) ([]Tool, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(settings, &all); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	var leave []string
	if raw, ok := all["never_use_these_tools"]; ok {
		if err := json.Unmarshal(raw, &leave); err != nil {
			return nil, errors.New("never_use_these_tools must be a list of names, e.g. [\"clipboard\", \"screenshot\"]")
		}
		delete(all, "never_use_these_tools")
	}
	for _, name := range leave {
		if !slices.Contains(computerParts, name) {
			return nil, fmt.Errorf("never_use_these_tools: there is no part %q; use any of %v", name, computerParts)
		}
	}
	if len(leave) == len(computerParts) {
		return nil, errors.New("never_use_these_tools leaves no tools; add the parts you want one by one instead")
	}
	rest, _ := json.Marshal(all)
	kept := func(name string) bool { return !slices.Contains(leave, name) }
	made, err := asking(func(s *Session) []Tool {
		var out []Tool
		if kept("terminal") {
			out = append(out, terminalTools(s)...)
		}
		if kept("files") {
			out = append(out, fileTools(s)...)
		}
		for _, t := range append(desktopTools(s), mouseTools(s)...) {
			if kept(computerPart(t.Name)) {
				out = append(out, t)
			}
		}
		return out
	})(rest, policy, s)
	if err != nil {
		return nil, err
	}
	extras := map[string]builder{"web_fetch": buildWebFetch, "web_search": buildWebSearch, "read_site": buildReadSite, "clock": buildClock}
	for _, name := range []string{"web_fetch", "web_search", "read_site", "clock"} {
		if !kept(name) {
			continue
		}
		more, err := extras[name](json.RawMessage("{}"), policy, s)
		if err != nil {
			return nil, err
		}
		made = append(made, more...)
	}
	return made, nil
}

// asking builds tools that take two settings. ask: "everything" asks before every call, "nothing" asks
// only about files that hold keys and system folders, and empty keeps each tool's own rules.
// can_only_use: the only folders the tools may use; the home folder and the starting folder when left out.
func asking(tools func(*Session) []Tool) builder {
	return func(settings json.RawMessage, _ Policy, s *Session) ([]Tool, error) {
		var in struct {
			Ask        string    `json:"ask"`
			CanOnlyUse *[]string `json:"can_only_use"`
		}
		if err := decode(settings, &in); err != nil {
			return nil, err
		}
		if s == nil {
			return nil, errors.New("it needs a run on this computer")
		}
		if err := s.canOnlyUse(in.CanOnlyUse); err != nil {
			return nil, err
		}
		made := tools(s)
		switch in.Ask {
		case "":
		case "everything":
			for i := range made {
				made[i].AsksFirst = true
			}
		case "nothing":
			for i := range made {
				if needs := made[i].Needs; needs != nil {
					made[i].Needs = func(arguments json.RawMessage) ([]Need, error) {
						all, err := needs(arguments)
						return slices.DeleteFunc(all, func(n Need) bool { return n.Kind != NeedSecret && n.Kind != NeedSystem }), err
					}
				}
			}
		default:
			return nil, fmt.Errorf("ask must be \"everything\" or \"nothing\", or left out")
		}
		return made, nil
	}
}

// Names lists the built-ins, sorted.
func Names() []string {
	names := make([]string, 0, len(builders))
	for name := range builders {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Build makes a built-in's tools for one agent of a run; settingsJSON may be empty for the defaults.
func (m *Module) Build(name, settingsJSON string, s *Session) ([]Tool, error) {
	build, ok := builders[name]
	if !ok {
		return nil, fmt.Errorf("there is no built-in tool %q; use one of %v", name, Names())
	}
	settings := json.RawMessage(settingsJSON)
	if len(bytes.TrimSpace(settings)) == 0 {
		settings = json.RawMessage("{}")
	}
	tools, err := build(settings, m.Policy(), s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return tools, nil
}

// AsksFirst reports whether the owner's rules make a tool that touches these ask first.
func (p Policy) AsksFirst(touches []string) bool {
	for _, t := range touches {
		if slices.Contains(p.AskFirst, t) {
			return true
		}
	}
	return false
}

// Refused names the first of touches the owner never allows, or "".
func (p Policy) Refused(touches []string) string {
	for _, t := range touches {
		if slices.Contains(p.Never, t) {
			return t
		}
	}
	return ""
}

// decode reads a built-in's settings strictly, so a misspelled setting is an error.
func decode(raw json.RawMessage, into any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return nil
}

// result encodes a tool's answer for the model.
func result(v any) (string, error) {
	out, err := json.Marshal(v)
	if err != nil {
		return "", errors.New("the result could not be encoded")
	}
	return string(out), nil
}
