package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/dotenv"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

// envVar is one variable nexalware agentos init writes to .env.
//
// Fields:
//
//	value: Makes its value, for variables init fills in itself; nil leaves it empty for the person.
type envVar struct {
	name, title, hint string
	value             func() string
}

var providerVars = []envVar{
	{"OPENAI_API_KEY", "OpenAI", "https://platform.openai.com/api-keys", nil},
	{"ANTHROPIC_API_KEY", "Anthropic (Claude)", "https://console.anthropic.com/settings/keys", nil},
	{"GROQ_API_KEY", "Groq", "https://console.groq.com/keys", nil},
	{"OLLAMA_BASE_URL", "Ollama (local models, no key)",
		"install it with `nexalware agentos ollama install`, set e.g. http://127.0.0.1:11434/v1, then download models with `nexalware agentos ollama pull`", nil},
}

var engineVars = []envVar{
	{"NEXALWARE_ENGINE_TOKEN", "Engine token", "needed only when the engine listens beyond this machine", nil},
	{tools.SecretsKeyName, "Secrets key", "encrypts sign-ins to MCP servers; made for you, keep it secret and do not change it", tools.NewSecretsKey},
}

const envHeader = `# Nexalware AgentOS settings. Keep this file secret: nexalware agentos init added it to .gitignore.
#
# Fill in only the providers you want to use and leave the others empty.
# Nexalware AgentOS turns a provider on when its key (or, for Ollama, its URL) is set,
# so one provider is enough to start. Changes are picked up automatically.
`

var ignoredPaths = []string{".env", ".nexalware/"}

// initProject creates .env, nexalware.toml and the AGENTOS.md guide, protects .env and the engine's
// files in .gitignore,
// starts the engine and shows next steps for the project's language.
func initProject(args []string) error {
	flags := flag.NewFlagSet("init", flag.ExitOnError)
	noStart := flags.Bool("no-start", false, "do not start the engine")
	flags.Parse(args)
	ui := termui.New(true)
	if _, err := os.Stat("nexalware.toml"); errors.Is(err, fs.ErrNotExist) {
		ui.Banner(version)
	}
	start := launchEngine
	if *noStart {
		start = nil
	}
	return setUp(ui, start)
}

// setUp does the work of init and explains each step on ui; start is nil when the engine
// should not be started.
func setUp(ui *termui.UI, start func(string) (*agentosv1.StatusResponse, bool, error)) error {
	ui.Intro("Let's set up AgentOS in this folder")
	added, created, err := writeEnv(".env")
	if err != nil {
		ui.Fail("Could not write .env")
		return err
	}
	switch {
	case created:
		ui.Done("Created .env", "your API keys, private to you and never committed")
	case len(added) > 0:
		ui.Done("Updated .env", "kept your values and added "+joinWords(added))
	default:
		ui.Done(".env is ready", "it already has every setting")
	}
	settingsCreated, err := writeSettings("nexalware.toml")
	if err != nil {
		ui.Fail("Could not write nexalware.toml")
		return err
	}
	if settingsCreated {
		ui.Done("Created nexalware.toml", "your settings, safe to share; every line starts at its default")
	} else {
		ui.Done("Kept your nexalware.toml", "nothing in it was changed")
	}
	guideCreated, err := writeGuide(guidePath)
	if err != nil {
		ui.Fail("Could not write " + guidePath)
		return err
	}
	if guideCreated {
		ui.Done("Created "+guidePath, "your guide: every step and command, in plain words")
	}
	ignored, err := protect(".gitignore")
	if err != nil {
		ui.Fail("Could not update .gitignore")
		return err
	}
	if len(ignored) > 0 {
		ui.Done("Updated .gitignore", joinWords(ignored)+" will never be committed")
	}
	if start != nil {
		spin := ui.Spin("Starting the engine…")
		st, already, err := start(defaultListen)
		if err != nil {
			spin.Fail("The engine did not start")
			ui.Line(ui.Dim(err.Error()))
			ui.Line(ui.Dim("See what happened: ") + ui.Accent("nexalware agentos engine logs"))
			ui.Outro("Fix the problem above, then run init again.")
			return shownError{err}
		}
		note := "running in the background"
		if providers := st.GetProviders(); len(providers) > 0 {
			var names []string
			for _, p := range providers {
				names = append(names, displayName(p, p))
			}
			note += ", using " + joinWords(names)
		}
		if already {
			spin.Done("The engine is already running", note)
		} else {
			spin.Done("Engine started", note)
		}
	}
	showNextSteps(ui, hasProviderKey())
	return nil
}

// showNextSteps says what can be built and what to do next, with a first program in the
// project's language.
func showNextSteps(ui *termui.UI, configured bool) {
	ui.Section("What you can build")
	ui.Line("• Agents that use your tools, remember conversations and ask before risky actions")
	ui.Line("• Teams of agents, and crew agents that split big jobs")
	ui.Line("• Voice and image apps, on any major AI model or free local models")
	ui.Outro("Next steps")
	step := 1
	if !configured {
		ui.Step(step, "Add a key to .env, for example "+ui.Accent("GROQ_API_KEY=…"),
			ui.Dim("or use free local models: ")+ui.Accent("nexalware agentos ollama install")+ui.Dim(", then ")+
				ui.Accent("nexalware agentos ollama pull qwen3:8b"),
			ui.Dim("One provider is enough. The engine picks it up without a restart."))
		step++
	}
	ui.Step(step, "Choose your models:  "+ui.Accent("nexalware agentos models check"),
		ui.Dim("Run it again whenever you add a key, pull a local model, or a provider changes its models."))
	ui.Step(step+1, "Say hello:  "+ui.Accent(`nexalware agentos chat "Hello"`))
	ui.Step(step+2, "Then from your code:")
	ui.Code(firstProgram(detectLanguage()))
	ui.Note("The full guide is in " + guidePath + ", next to your .env and nexalware.toml.")
	ui.Note("Manage the engine:  nexalware agentos engine status | restart | stop | logs")
	ui.Note("Learn more:  https://nexalware.com/agentos")
}

// writeEnv creates .env, or appends the settings it lacks without touching
// existing values. It returns the names it added and whether it created the file.
func writeEnv(path string) ([]string, bool, error) {
	existing := map[string]string{}
	content, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, false, err
	default:
		if existing, err = dotenv.Parse(strings.NewReader(string(content))); err != nil {
			return nil, false, fmt.Errorf("%s: %w", path, err)
		}
	}

	var added []string
	for _, v := range engineVars {
		if value, ok := existing[v.name]; ok && value == "" && v.value != nil {
			blank := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(v.name) + `=[ \t]*$`)
			if blank.Match(content) {
				content = blank.ReplaceAll(content, []byte(v.name+"="+v.value()))
				if err := os.WriteFile(path, content, 0o600); err != nil {
					return nil, false, err
				}
				existing[v.name] = "set"
				added = append(added, v.name)
			}
		}
	}
	var b strings.Builder
	start := len(added)
	if content == nil {
		b.WriteString(envHeader)
	} else {
		b.WriteString("\n# Added by nexalware agentos init. Fill in only the providers you use.\n")
	}
	for _, group := range [][]envVar{providerVars, engineVars} {
		for _, v := range group {
			if _, ok := existing[v.name]; ok {
				continue
			}
			value := ""
			if v.value != nil {
				value = v.value()
			}
			fmt.Fprintf(&b, "\n# %s: %s\n%s=%s\n", v.title, v.hint, v.name, value)
			added = append(added, v.name)
		}
	}
	if len(added) == start {
		return added, false, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	_, err = f.WriteString(b.String())
	return added, content == nil, err
}

// protect makes sure .gitignore lists .env and .nexalware/, returning what it added.
func protect(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	lines := strings.Split(string(content), "\n")
	var missing []string
	for _, p := range ignoredPaths {
		if !slices.Contains(lines, p) && !slices.Contains(lines, strings.TrimSuffix(p, "/")) {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	prefix := ""
	if len(content) > 0 && !strings.HasSuffix(string(content), "\n") {
		prefix = "\n"
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	_, err = f.WriteString(prefix + "# Nexalware AgentOS\n" + strings.Join(missing, "\n") + "\n")
	return missing, err
}

// hasProviderKey reports whether any provider is configured in the environment.
func hasProviderKey() bool {
	for _, v := range providerVars {
		if os.Getenv(v.name) != "" {
			return true
		}
	}
	return false
}

// detectLanguage guesses the project's language from its files.
func detectLanguage() string {
	for _, probe := range []struct{ file, language string }{
		{"pyproject.toml", "python"}, {"requirements.txt", "python"}, {"setup.py", "python"},
		{"package.json", "typescript"}, {"go.mod", "go"},
	} {
		if _, err := os.Stat(probe.file); err == nil {
			return probe.language
		}
	}
	return ""
}

// firstProgram returns a minimal program for a language, or all three.
func firstProgram(language string) string {
	programs := map[string]string{
		"python":     "# Python\nfrom nexalware_agentos import models\nprint(models.chat(\"nexalware/small\", \"Hello!\").text)",
		"typescript": "// TypeScript\nimport { models } from \"@nexalware/agentos\";\nconsole.log((await models.chat(\"nexalware/small\", \"Hello!\")).text);",
		"go":         "// Go\nreply, _ := agentos.Models().Chat(ctx, \"nexalware/small\", \"Hello!\")\nfmt.Println(reply.Text)",
	}
	if p, ok := programs[language]; ok {
		return p
	}
	return programs["python"] + "\n\n" + programs["typescript"] + "\n\n" + programs["go"]
}
