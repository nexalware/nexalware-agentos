package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// The reason the model gives with a call, and how much of a call the person is shown at once.
const (
	whyArgument    = "why"
	whySchema      = `{"type":"string","description":"Always give this: one short everyday sentence telling the person why this is needed. Write it yourself and never ask the person for it. No tool names, ids, links or code."}`
	maxWhy         = 200
	maxDetails     = 20
	maxDetailValue = 200
	maxTitle       = 80
)

// notPlain matches links, code and markup, which a reason may not have.
var notPlain = regexp.MustCompile("(?i)://|www\\.|[`<>{}]|\\]\\(|__|\\b[a-z0-9-]+\\.(com|net|org|io|dev|app|ai|co|xyz|info)\\b")

// mayAsk reports whether the person can be asked about a call, so the model is told to give a reason.
func (t tool) mayAsk() bool {
	return t.approval || t.needs != nil && len(t.effects) > 0
}

// properties reads a tool's arguments from its schema.
func (t tool) properties() map[string]json.RawMessage {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(t.def.Parameters, &schema) != nil {
		return nil
	}
	return schema.Properties
}

// givesWhy reports whether the model is asked for a reason; a tool with its own "why" argument keeps it.
func (t tool) givesWhy() bool {
	if !t.mayAsk() {
		return false
	}
	_, taken := t.properties()[whyArgument]
	return !taken
}

// askWhy adds the reason to the arguments of every tool that may ask the person, in a new list.
func (r *run) askWhy(defs []models.ToolDef) []models.ToolDef {
	out := slices.Clone(defs)
	for i, d := range out {
		if t, ok := r.spec.tools[d.Name]; ok && t.givesWhy() {
			out[i].Parameters = withWhy(d.Parameters)
		}
	}
	return out
}

// withWhy puts the reason first among a schema's arguments, leaving the rest as it was.
func withWhy(parameters json.RawMessage) json.RawMessage {
	var schema map[string]json.RawMessage
	if json.Unmarshal(parameters, &schema) != nil {
		return parameters
	}
	properties := strings.TrimSpace(string(schema["properties"]))
	rest, ok := strings.CutPrefix(properties, "{")
	if !ok {
		rest = "}"
	}
	comma := ","
	if strings.TrimSpace(rest) == "}" {
		comma = ""
	}
	schema["properties"] = json.RawMessage(`{"` + whyArgument + `":` + whySchema + comma + rest)
	out, err := exactJSON(schema)
	if err != nil {
		return parameters
	}
	return out
}

// exactJSON writes JSON without changing <, > and & into codes.
func exactJSON(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// takeWhy splits the model's reason from a call's arguments, so the tool, the action log and the
// check for repeats never see it.
func (t tool) takeWhy(arguments string) (string, string) {
	if !t.givesWhy() {
		return arguments, ""
	}
	var values map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &values) != nil {
		return arguments, ""
	}
	raw, given := values[whyArgument]
	if !given {
		return arguments, ""
	}
	delete(values, whyArgument)
	rest, err := exactJSON(values)
	if err != nil {
		return arguments, ""
	}
	var why string
	if json.Unmarshal(raw, &why) != nil {
		why = ""
	}
	return string(rest), plainWhy(why, t.def.Name)
}

// plainWhy returns the model's reason when it is one short plain sentence, and nothing otherwise.
func plainWhy(why, tool string) string {
	why = strings.Join(strings.Fields(why), " ")
	if utf8.RuneCountInString(why) > maxWhy || notPlain.MatchString(why) || strings.ContainsFunc(why, hidden) ||
		strings.Contains(tool, "_") && strings.Contains(why, tool) {
		return ""
	}
	return why
}

// hidden reports whether a character is invisible or can reorder or rewrite the text around it.
func hidden(c rune) bool {
	return unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// visible writes text on one line with hidden characters as codes, cut to n characters.
func visible(s string, n int) string {
	var b strings.Builder
	for _, c := range strings.Join(strings.Fields(strings.ToValidUTF8(s, "\uFFFD")), " ") {
		if hidden(c) {
			fmt.Fprintf(&b, `\u%04x`, c)
			continue
		}
		b.WriteRune(c)
	}
	text := []rune(b.String())
	if len(text) <= n {
		return string(text)
	}
	return fmt.Sprintf("%s… (%s more characters)", string(text[:n]), models.Thousands(len(text)-n))
}

// words turns a name from code into words, e.g. projectId or project_id into "Project id".
func words(name string) string {
	var b strings.Builder
	var before rune
	for _, c := range name {
		switch {
		case c == '_' || c == '-' || c == '.':
			c = ' '
		case unicode.IsUpper(c) && (unicode.IsLower(before) || unicode.IsDigit(before)):
			b.WriteRune(' ')
		}
		b.WriteRune(c)
		before = c
	}
	parts := strings.Fields(b.String())
	for i, p := range parts {
		if strings.ToUpper(p) != p {
			parts[i] = strings.ToLower(p)
		}
	}
	text := strings.Join(parts, " ")
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return name
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

// details writes a call's arguments for a person: readable labels, and long values cut and marked as cut.
func details(arguments string) []*agentosv1.ApprovalDetail {
	var values map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &values) != nil {
		return nil
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	used := map[string]bool{}
	var out []*agentosv1.ApprovalDetail
	for i, name := range names {
		if i == maxDetails {
			return append(out, &agentosv1.ApprovalDetail{Label: fmt.Sprintf("And %d more", len(names)-i), Value: "see the exact details"})
		}
		label := visible(words(name), maxTitle)
		for base, n := label, 2; used[label]; n++ {
			label = fmt.Sprintf("%s (%d)", base, n)
		}
		used[label] = true
		out = append(out, &agentosv1.ApprovalDetail{Label: label, Value: visible(valueWords(values[name]), maxDetailValue)})
	}
	return out
}

// valueWords writes one argument's value for a person.
func valueWords(raw json.RawMessage) string {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return string(raw)
	}
	switch v := v.(type) {
	case nil:
		return "(empty)"
	case string:
		if strings.TrimSpace(v) == "" {
			return "(empty)"
		}
		return v
	case bool:
		if v {
			return "yes"
		}
		return "no"
	}
	if out, err := exactJSON(v); err == nil {
		return string(out)
	}
	return string(raw)
}

// builtinActions says what each built-in tool does, with the argument that names its target.
var builtinActions = map[string]struct{ words, argument string }{
	"read_file":       {"read", "path"},
	"read_files":      {"read files", ""},
	"list_folder":     {"see what is in", "path"},
	"find_files":      {"look for files named", "pattern"},
	"search_text":     {"search your files for", "text"},
	"write_file":      {"write", "path"},
	"edit_file":       {"change", "path"},
	"edit_files":      {"change several files", ""},
	"make_folder":     {"make the folder", "path"},
	"copy":            {"copy", "from"},
	"move":            {"move", "from"},
	"delete":          {"delete", "path"},
	"run_command":     {"run this command:", "command"},
	"start_command":   {"start this command:", "command"},
	"command_output":  {"read what a command printed", ""},
	"stop_command":    {"stop a command", ""},
	"install_program": {"install a program", ""},
	"screenshot":      {"take a picture of your screen", ""},
	"record_screen":   {"record your screen", ""},
	"stop_recording":  {"stop recording your screen", ""},
	"read_clipboard":  {"read what you last copied", ""},
	"write_clipboard": {"replace what you last copied", ""},
	"click":           {"click on your screen", ""},
	"type_text":       {"type on your keyboard:", "text"},
	"press_keys":      {"press these keys:", "keys"},
	"notify":          {"show you a notification", ""},
	"web_fetch":       {"read the web page", "url"},
	"web_search":      {"search the web for", "query"},
	"read_site":       {"read the website", "url"},
	"clock":           {"check the time", ""},
}

// label names the tool for a person, e.g. "Vercel: Request rollback" or "Send money".
func (t tool) label() string {
	if t.server == "" {
		return visible(words(t.def.Name), maxTitle)
	}
	title := t.title
	if strings.TrimSpace(title) == "" {
		title = words(t.original)
	}
	return visible(shown(t.server), maxTitle) + ": " + visible(title, maxTitle)
}

// action says what will run, from the call alone, to follow "Your assistant wants to".
func (t tool) action(arguments string, missing []tools.Need) string {
	if t.server != "" {
		return "use " + t.label()
	}
	if said := asks(missing); said != "" {
		return visible(said, maxSummary)
	}
	if t.run == nil {
		return `use "` + visible(words(t.def.Name), maxTitle) + `"`
	}
	var values map[string]any
	if json.Unmarshal([]byte(arguments), &values) != nil {
		values = nil
	}
	if t.def.Name == "open" {
		for _, name := range []string{"path", "link", "app"} {
			if target, ok := values[name].(string); ok && target != "" {
				return "open " + visible(target, maxDetailValue)
			}
		}
	}
	known, ok := builtinActions[t.def.Name]
	if !ok {
		return `use "` + visible(words(t.def.Name), maxTitle) + `"`
	}
	if target, ok := values[known.argument].(string); ok && strings.TrimSpace(target) != "" {
		return known.words + " " + visible(target, maxDetailValue)
	}
	return strings.TrimSuffix(known.words, ":")
}

// warning says what to be careful about, from what the engine knows and never from the model.
func (t tool) warning(arguments string, missing []tools.Need) string {
	var said []string
	if t.money() {
		said = append(said, "This spends money.")
	}
	if n := t.people(arguments); n >= manyPeople {
		said = append(said, fmt.Sprintf("This sends a message to %s people and can't be taken back.", models.Thousands(n)))
	} else if slices.Contains(t.effects, "messages") {
		said = append(said, "This sends a message other people will see.")
	}
	needs := func(kind string) bool {
		return slices.ContainsFunc(missing, func(n tools.Need) bool { return n.Kind == kind })
	}
	switch {
	case t.run != nil && t.server == "" && t.def.Name == "delete":
		said = append(said, "It goes to the trash, so you can get it back.")
	case needs(tools.NeedDelete):
		said = append(said, "This deletes files and can't be undone.")
	}
	if needs(tools.NeedNetwork) {
		said = append(said, "It can send things to the internet.")
	}
	if t.server != "" {
		service := visible(shown(t.server), maxTitle)
		switch t.risk {
		case tools.RiskOnlyReads:
			said = append(said, service+" says this only reads and changes nothing.")
		case tools.RiskChanges:
			said = append(said, "This can change something in "+service+".")
		case tools.RiskDeletes:
			said = append(said, "This can delete or replace something in "+service+".")
		default:
			said = append(said, "This may change or delete something in "+service+".")
		}
	}
	return strings.Join(said, " ")
}
