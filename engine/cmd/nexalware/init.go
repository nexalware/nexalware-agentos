package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/nexalware/agentos/engine/internal/dotenv"
)

// envVar is one variable nexalware agentos init writes to .env.
type envVar struct {
	name, title, hint string
}

var providerVars = []envVar{
	{"OPENAI_API_KEY", "OpenAI", "https://platform.openai.com/api-keys"},
	{"ANTHROPIC_API_KEY", "Anthropic (Claude)", "https://console.anthropic.com/settings/keys"},
	{"GROQ_API_KEY", "Groq", "https://console.groq.com/keys"},
	{"OLLAMA_BASE_URL", "Ollama (local models, no key)",
		"install it with `nexalware agentos ollama install`, set e.g. http://127.0.0.1:11434/v1, then download models with `nexalware agentos ollama pull`"},
}

var engineVars = []envVar{
	{"NEXALWARE_ENGINE_TOKEN", "Engine token", "needed only when the engine listens beyond this machine"},
}

const envHeader = `# Nexalware AgentOS settings. Keep this file secret: nexalware agentos init added it to .gitignore.
#
# Fill in only the providers you want to use and leave the others empty.
# Nexalware AgentOS turns a provider on when its key (or, for Ollama, its URL) is set,
# so one provider is enough to start. Changes are picked up automatically.
`

var ignoredPaths = []string{".env", ".nexalware/"}

// initProject creates .env, protects it and the engine's files in .gitignore,
// starts the engine and prints next steps for the project's language.
func initProject(args []string) error {
	flags := flag.NewFlagSet("init", flag.ExitOnError)
	noStart := flags.Bool("no-start", false, "do not start the engine")
	flags.Parse(args)

	added, created, err := writeEnv(".env")
	if err != nil {
		return err
	}
	switch {
	case created:
		fmt.Println("created .env with every supported setting; all providers are optional")
	case len(added) > 0:
		fmt.Printf("kept your .env and added the missing settings: %s\n", strings.Join(added, ", "))
	default:
		fmt.Println(".env already has every setting")
	}
	settingsCreated, err := writeSettings("nexalware.toml")
	if err != nil {
		return err
	}
	if settingsCreated {
		fmt.Println("created nexalware.toml with every engine setting at its default; change any you like")
	}
	ignored, err := protect(".gitignore")
	if err != nil {
		return err
	}
	if len(ignored) > 0 {
		fmt.Printf("added %s to .gitignore so keys and engine files are never committed\n", strings.Join(ignored, " and "))
	}
	if !*noStart {
		if err := startEngine(defaultListen); err != nil {
			return err
		}
	}
	printNextSteps(hasProviderKey())
	return nil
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

	var b strings.Builder
	var added []string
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
			fmt.Fprintf(&b, "\n# %s: %s\n%s=\n", v.title, v.hint, v.name)
			added = append(added, v.name)
		}
	}
	if len(added) == 0 {
		return nil, false, nil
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

// printNextSteps shows what to do next, with a first program in the project's language.
func printNextSteps(configured bool) {
	fmt.Println("\nNext steps:")
	step := 1
	if !configured {
		fmt.Printf("  %d. Open .env and fill in at least one provider; the others can stay empty.\n", step)
		fmt.Println("     The engine picks it up on the next request, no restart needed.")
		step++
	}
	fmt.Printf("  %d. Try it from the terminal: nexalware agentos chat \"Hello\"\n", step)
	fmt.Printf("  %d. Then from your code:\n\n%s\n", step+1, indent(firstProgram(detectLanguage())))
	fmt.Println("Manage the engine with: nexalware agentos engine status | restart | stop | logs")
	fmt.Println("Engine settings (timeouts, fallbacks, providers) are in nexalware.toml.")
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

// indent prefixes every line with spaces.
func indent(s string) string {
	return "     " + strings.ReplaceAll(s, "\n", "\n     ") + "\n"
}
