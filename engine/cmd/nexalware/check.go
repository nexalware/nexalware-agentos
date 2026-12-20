package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

// Timeouts of the checks, and the context window assumed when a provider does not say.
const (
	listTimeout    = 20 * time.Second
	probeTimeout   = 90 * time.Second
	defaultContext = 32_768
)

// levels are the quality levels, best first and the never-chosen one last, in plain words for the screen.
var levels = []struct {
	tier models.Tier
	name string
	use  string
}{
	{models.TierFrontier, "Best quality", "for the hardest tasks"},
	{models.TierStandard, "Everyday", "for most tasks"},
	{models.TierSmall, "Fast and cheap", "for simple tasks"},
	{models.TierPremium, "Very expensive", "only when your code names it"},
}

// providerNames are how providers are named on screen.
var providerNames = map[string]string{"anthropic": "Anthropic", "groq": "Groq", "openai": "OpenAI", "ollama": "Ollama"}

// smallName matches cloud model names that are usually the fast, cheap ones.
var smallName = regexp.MustCompile(`(?i)(mini|nano|small|haiku|flash|lite|instant|(^|[^0-9])[1-9]b\b)`)

// offer is what one provider answered.
type offer struct {
	provider models.ProviderConfig
	models   []models.Offered
	err      error
}

// candidate is a new model the user may add.
type candidate struct {
	offered  models.Offered
	provider models.ProviderConfig
	tested   bool
	passed   bool
	commands bool
	tier     models.Tier
}

// checkModels runs nexalware agentos models check: it asks each provider what it offers, then,
// one question at a time, adds new models and stops using removed ones in nexalware.toml.
func checkModels(args []string) error {
	flags := flag.NewFlagSet("models check", flag.ExitOnError)
	yes := flags.Bool("yes", false, "answer every question with its default and save, e.g. in scripts")
	noTest := flags.Bool("no-test", false, "add new models without the practice tasks")
	flags.Parse(args)
	ui := termui.New(*yes)
	err := runCheck(ui, "nexalware.toml", *yes, *noTest)
	if errors.Is(err, termui.ErrCancelled) {
		ui.Outro("Stopped. Nothing was changed.")
		return nil
	}
	return err
}

// runCheck is the whole check, on one screen.
func runCheck(ui *termui.UI, config string, yes, noTest bool) error {
	ui.Intro("Checking your models")
	if _, err := os.Stat(config); errors.Is(err, fs.ErrNotExist) {
		ui.Fail("There is no nexalware.toml in this folder.")
		ui.Outro("Run " + ui.Accent("nexalware agentos init") + " first, then this check.")
		return nil
	}
	files := kernel.Files{Config: config, Env: ".env", Base: environment()}
	resolved, catalog, err := models.ReadConfigured(files, otherModules()...)
	if err != nil {
		ui.Fail("nexalware.toml or .env has a mistake: " + err.Error())
		ui.Outro("Fix it, then run this check again.")
		return nil
	}
	if len(resolved.Providers) == 0 {
		ui.Warn("No AI provider is set up yet.")
		ui.Line("Add a key to .env, e.g. " + ui.Accent("GROQ_API_KEY=…") + ", or set " + ui.Accent("OLLAMA_BASE_URL=http://127.0.0.1:11434/v1"))
		ui.Line("for models on this computer.")
		ui.Outro("Then run " + ui.Accent("nexalware agentos models check") + " again.")
		return nil
	}

	offers := askProviders(ui, resolved.Providers)
	offeredNames := map[string]bool{}
	reached := map[string]bool{}
	for _, o := range offers {
		if o.err != nil {
			ui.Warn(fmt.Sprintf("Couldn't reach %s: %s", displayName(o.provider.Name, o.provider.Kind), plainError(o.provider.Kind, o.err)))
			continue
		}
		reached[o.provider.Name] = true
		for _, m := range o.models {
			offeredNames[m.Model] = true
		}
	}
	ui.Gap()

	showReady(ui, catalog, offeredNames)
	advice := models.PlanningAdvice(catalog, resolved.MostOutput, func(m models.ChatModel) bool { return offeredNames[m.Model] })
	if advice != "" && len(reached) > 0 {
		ui.Line(advice)
		ui.Gap()
	}
	gone := findRemoved(ui, catalog, offers, offeredNames, reached, resolved.Unavailable)
	candidates := findNew(offers, catalog, resolved.Unavailable)

	if !ui.Interactive() && !yes {
		return report(ui, candidates, gone)
	}
	var added []candidate
	if len(candidates) > 0 {
		if added, err = chooseNew(ui, candidates); err != nil {
			return err
		}
	}
	if len(added) > 0 && !noTest {
		if err := practice(ui, added); err != nil {
			return err
		}
	}
	var kept []candidate
	for _, c := range added {
		tier, err := chooseLevel(ui, c)
		if err != nil {
			return err
		}
		if tier != "" {
			c.tier = tier
			kept = append(kept, c)
		}
	}

	if len(kept) == 0 && len(gone) == 0 {
		ui.Outro("Everything is up to date. Nothing to change.")
		return nil
	}
	help := changeLines(kept, gone)
	help = append(help, "", "Anything you wrote in the file yourself stays as it is.")
	save, err := ui.Confirm("Save these changes to nexalware.toml?", help, "Yes, save", "No, change nothing", true)
	if err != nil {
		return err
	}
	if !save {
		ui.Outro("Nothing was changed.")
		return nil
	}
	if err := saveModels(config, files, entries(kept), gone); err != nil {
		ui.Fail("Could not save: " + err.Error())
		ui.Outro("nexalware.toml was left as it was.")
		return nil
	}
	ui.Outro("Saved. Your app uses these models from its next request; no restart needed.")
	return nil
}

// report lists what a check found without asking or saving, for runs without a terminal.
func report(ui *termui.UI, candidates []candidate, gone []models.Unavailable) error {
	if len(candidates) == 0 && len(gone) == 0 {
		ui.Outro("Everything is up to date. Nothing to change.")
		return nil
	}
	if len(candidates) > 0 {
		ui.Done(fmt.Sprintf("Found %d models that are not on your list yet", len(candidates)), "")
		for _, c := range candidates {
			ui.Line(fmt.Sprintf("%-40s %s", c.offered.Model, ui.Dim(hintFor(c))))
		}
	}
	ui.Outro("Nothing saved. Run this in a terminal to choose, or add " + ui.Accent("--yes") +
		" to stop using removed models and add the ones on this computer.")
	return nil
}

// askProviders asks every provider at the same time what it offers, with a spinner meanwhile.
func askProviders(ui *termui.UI, providers []models.ProviderConfig) []offer {
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = displayName(p.Name, p.Kind)
	}
	done := ui.Spin("Asking " + joinWords(names) + " what they offer…")
	offers := make([]offer, len(providers))
	client := &http.Client{}
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
			defer cancel()
			list, err := models.ListOffered(ctx, p, client)
			offers[i] = offer{provider: p, models: list, err: err}
		}()
	}
	wg.Wait()
	answered := 0
	for _, o := range offers {
		if o.err == nil {
			answered++
		}
	}
	done.Done(fmt.Sprintf("Heard back from %d of %d providers", answered, len(providers)), "")
	return offers
}

// showReady lists, for each quality level, the model your app uses first.
func showReady(ui *termui.UI, catalog *models.Catalog, offered map[string]bool) {
	var lines []string
	for _, l := range levels {
		for _, m := range catalog.Chat {
			if m.Tier == l.tier && l.tier != models.TierPremium && offered[m.Model] {
				lines = append(lines, fmt.Sprintf("%-16s %s", l.name, m.Model))
				break
			}
		}
	}
	if len(lines) == 0 {
		ui.Warn("None of our listed models is available from your providers yet.")
		return
	}
	ui.Done("Ready to use", "")
	for _, line := range lines {
		ui.Line(line)
	}
	ui.Gap()
}

// findRemoved lists catalog models a reachable cloud provider no longer offers, and tells about
// local models that are listed but not downloaded.
func findRemoved(ui *termui.UI, catalog *models.Catalog, offers []offer, offered, reached map[string]bool, known []models.Unavailable) []models.Unavailable {
	kinds := map[string]string{}
	for _, o := range offers {
		kinds[o.provider.Name] = o.provider.Kind
	}
	var gone []models.Unavailable
	seen := map[string]bool{}
	for _, m := range catalog.Chat {
		provider, native, _ := strings.Cut(m.Model, "/")
		if seen[m.Model] || !reached[provider] || offered[m.Model] {
			continue
		}
		seen[m.Model] = true
		if kinds[provider] == "ollama" {
			ui.Line(ui.Dim(fmt.Sprintf("%s is on our list but not downloaded. To use it: ollama pull %s", m.Model, native)))
			continue
		}
		ui.Warn(fmt.Sprintf("%s no longer offers %s. Your app will stop using it.", displayName(provider, kinds[provider]), m.Model))
		gone = append(gone, models.Unavailable{
			Model:  m.Model,
			Reason: fmt.Sprintf("%s stopped offering it (checked %s)", displayName(provider, kinds[provider]), time.Now().Format("2006-01-02")),
		})
	}
	for _, u := range known {
		if offered[u.Model] {
			ui.Line(ui.Dim(u.Model + " is offered again. To use it, delete its [[models.unavailable]] entry in nexalware.toml."))
		}
	}
	if len(gone) > 0 {
		ui.Gap()
	}
	return gone
}

// findNew lists offered models that are neither on the list nor marked unavailable.
func findNew(offers []offer, catalog *models.Catalog, unavailable []models.Unavailable) []candidate {
	var out []candidate
	for _, o := range offers {
		for _, m := range o.models {
			_, listed := catalog.Lookup(m.Model)
			skipped := slices.ContainsFunc(unavailable, func(u models.Unavailable) bool { return u.Model == m.Model })
			if !listed && !skipped {
				out = append(out, candidate{offered: m, provider: o.provider})
			}
		}
	}
	return out
}

// chooseNew asks which new models to add; models on this computer are ticked already.
func chooseNew(ui *termui.UI, candidates []candidate) ([]candidate, error) {
	options := make([]termui.Option, len(candidates))
	var preset []int
	for i, c := range candidates {
		options[i] = termui.Option{Label: c.offered.Model, Hint: hintFor(c)}
		if c.offered.Local {
			preset = append(preset, i)
		}
	}
	question := fmt.Sprintf("Found %d new models. Which should your app use?", len(candidates))
	if len(candidates) == 1 {
		question = "Found 1 new model. Should your app use it?"
	}
	help := []string{"Models you don't pick can still be used by their full name in code."}
	picked, err := ui.MultiSelect(question, help, options, preset)
	if err != nil {
		return nil, err
	}
	out := make([]candidate, 0, len(picked))
	for _, i := range picked {
		out = append(out, candidates[i])
	}
	return out, nil
}

// hintFor is a model's hint in plain words.
func hintFor(c candidate) string {
	o := c.offered
	if o.Local {
		text := "runs on this computer, free"
		switch {
		case o.Tools != nil && *o.Tools:
			text += ", can use tools"
		case o.Tools != nil:
			text += ", chat only (can't use tools)"
		}
		return text
	}
	return displayName(c.provider.Name, c.provider.Kind)
}

// practice offers the practice tasks to the new models that may use tools, then runs them on each:
// the tools task, then, for a model that passed it, the commands task.
func practice(ui *termui.UI, added []candidate) error {
	var testable []int
	cloud := false
	for i, c := range added {
		if c.offered.Tools != nil && !*c.offered.Tools {
			ui.Line(ui.Dim(c.offered.Model + " can't use tools (Ollama says), so agents won't use it. It can still chat."))
			continue
		}
		testable = append(testable, i)
		cloud = cloud || !c.offered.Local
	}
	if len(testable) == 0 {
		return nil
	}
	cost := "Free: they run on this computer."
	if cloud {
		cost = "Costs about $0.01 for each cloud model. Models on this computer are free."
	}
	question := fmt.Sprintf("Test the %d new models before your agents use them?", len(testable))
	if len(testable) == 1 {
		question = "Test the new model before your agents use it?"
	}
	help := []string{
		"Agents use tools, like checking the weather or running a command on your",
		"computer, and some models are bad at it. We give each model two short",
		"practice tasks: one with a tool, one with commands on a pretend computer.",
		cost,
	}
	test, err := ui.Confirm(question, help, "Yes, test them", "Not now", true)
	if err != nil || !test {
		if err == nil {
			ui.Line(ui.Dim("Skipped. Agents won't use them until they pass; run this check again to test them."))
			ui.Gap()
		}
		return err
	}
	for _, i := range testable {
		c := &added[i]
		done := ui.Spin("Testing " + c.offered.Model + "…")
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		err := models.ProbeTools(ctx, c.provider, &http.Client{}, c.offered.Model)
		cancel()
		c.tested, c.passed = true, err == nil
		if err != nil {
			done.Fail(c.offered.Model + " had trouble using tools")
			ui.Line(ui.Dim(plainError(c.provider.Kind, err) + ". Agents won't use it; it can still chat."))
			continue
		}
		ctx, cancel = context.WithTimeout(context.Background(), probeTimeout)
		err = models.ProbeCommands(ctx, c.provider, &http.Client{}, c.offered.Model)
		cancel()
		c.commands = err == nil
		if err == nil {
			done.Done(c.offered.Model+" passed both", "your agents can use it, also for computer tasks")
			continue
		}
		done.Warn(c.offered.Model + " passed the tools task but made mistakes with commands")
		ui.Line(ui.Dim(plainError(c.provider.Kind, err) + ". Agents can use it, but agents that run commands will show a warning."))
	}
	ui.Gap()
	return nil
}

// chooseLevel asks which quality level a new model belongs to, with our guess first; "" means skip it.
func chooseLevel(ui *termui.UI, c candidate) (models.Tier, error) {
	guess := guessTier(c.offered)
	options := make([]termui.Option, 0, len(levels)+1)
	def := 0
	for i, l := range levels {
		hint := l.use
		if l.tier == guess {
			hint += "   (our guess)"
			def = i
		}
		options = append(options, termui.Option{Label: l.name, Hint: hint})
	}
	options = append(options, termui.Option{Label: "Don't use it yet"})
	help := []string{"This decides which tasks it gets. You can change it later in nexalware.toml."}
	i, err := ui.Select("How good is "+c.offered.Model+"?", help, options, def)
	if err != nil || i == len(levels) {
		return "", err
	}
	return levels[i].tier, nil
}

// guessTier suggests a level: by size for local models, by name for others; never the best.
func guessTier(o models.Offered) models.Tier {
	if o.Local {
		size, err := strconv.ParseFloat(strings.TrimRight(strings.ToUpper(o.Size), "B"), 64)
		if err == nil && size >= 30 {
			return models.TierStandard
		}
		return models.TierSmall
	}
	if smallName.MatchString(o.Model) {
		return models.TierSmall
	}
	return models.TierStandard
}

// changeLines describes the changes, one per line.
func changeLines(kept []candidate, gone []models.Unavailable) []string {
	var lines []string
	for _, c := range kept {
		note := ""
		switch {
		case !c.passed:
			note = ", chat only"
		case !c.commands:
			note = ", not for commands"
		}
		lines = append(lines, fmt.Sprintf("+ Add          %-34s as %s%s", c.offered.Model, levelName(c.tier), note))
	}
	for _, g := range gone {
		lines = append(lines, fmt.Sprintf("− Stop using   %-34s (%s)", g.Model, strings.SplitN(g.Reason, " (", 2)[0]))
	}
	return lines
}

// entries turns the chosen models into catalog entries; only passed practice tasks earn "tools" and "commands".
func entries(kept []candidate) []models.ChatModel {
	out := make([]models.ChatModel, 0, len(kept))
	for _, c := range kept {
		m := models.ChatModel{Model: c.offered.Model, Tier: c.tier, ContextWindow: c.offered.ContextWindow, Inputs: []string{"text"}}
		if m.ContextWindow <= 0 {
			m.ContextWindow = defaultContext
		}
		if c.offered.Images {
			m.Inputs = append(m.Inputs, "image")
		}
		if c.passed {
			m.Features = []string{models.FeatureTools}
		}
		if c.commands {
			m.Features = append(m.Features, models.FeatureCommands)
		}
		if c.offered.Local {
			m.Price = &models.Price{}
		}
		out = append(out, m)
	}
	return out
}

// levelName is a tier's plain name.
func levelName(t models.Tier) string {
	for _, l := range levels {
		if l.tier == t {
			return l.name
		}
	}
	return string(t)
}

// saveModels appends the changes to nexalware.toml, never touching what is already there; the
// file is replaced only after the new version reads correctly.
func saveModels(config string, files kernel.Files, add []models.ChatModel, gone []models.Unavailable) error {
	old, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	info, err := os.Stat(config)
	if err != nil {
		return err
	}
	updated := append(old, renderModels(add, gone, time.Now())...)
	tmp, err := os.CreateTemp(filepath.Dir(config), ".nexalware.toml.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(updated); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		return err
	}
	files.Config = tmp.Name()
	if _, _, err := models.ReadConfigured(files, otherModules()...); err != nil {
		return fmt.Errorf("the new settings would not read correctly (%v)", err)
	}
	return os.Rename(tmp.Name(), config)
}

// renderModels writes the changes as TOML, under a note saying where they came from.
func renderModels(add []models.ChatModel, gone []models.Unavailable, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n# Added by `nexalware agentos models check` on %s. You can edit or delete\n", now.Format("2006-01-02"))
	b.WriteString("# these entries; the check never changes what is already in this file.\n")
	for _, m := range add {
		b.WriteString("\n[[models.chat]]\n")
		fmt.Fprintf(&b, "model = %s\n", strconv.Quote(m.Model))
		fmt.Fprintf(&b, "tier = %s          # %s\n", strconv.Quote(string(m.Tier)), levelName(m.Tier))
		fmt.Fprintf(&b, "context_window = %d\n", m.ContextWindow)
		fmt.Fprintf(&b, "inputs = %s\n", quoteList(m.Inputs))
		switch {
		case m.Has(models.FeatureCommands):
			fmt.Fprintf(&b, "features = %s    # passed both practice tasks on %s\n", quoteList(m.Features), now.Format("2006-01-02"))
		case len(m.Features) > 0:
			fmt.Fprintf(&b, "features = %s    # passed the tools task on %s; made mistakes with commands\n", quoteList(m.Features), now.Format("2006-01-02"))
		default:
			b.WriteString("features = []             # not tested with tools, so agents don't use it\n")
		}
		if m.Price != nil {
			b.WriteString("price = { input = 0, output = 0 }   # runs on this computer\n")
		} else {
			b.WriteString("# price = { input = 0.00, output = 0.00 }   # fill in from the provider's price page, in USD per million tokens; agents with max_cost_usd skip it until then\n")
		}
	}
	for _, g := range gone {
		b.WriteString("\n[[models.unavailable]]\n")
		fmt.Fprintf(&b, "model = %s\n", strconv.Quote(g.Model))
		fmt.Fprintf(&b, "reason = %s\n", strconv.Quote(g.Reason))
	}
	return b.String()
}

// quoteList writes a TOML list of strings.
func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = strconv.Quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// displayName names a provider on screen.
func displayName(name, kind string) string {
	if kind == "ollama" && name == "ollama" {
		return "Ollama (on this computer)"
	}
	if n, ok := providerNames[name]; ok {
		return n
	}
	return name
}

// joinWords lists names as "A, B and C".
func joinWords(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// plainError says what went wrong without the technical detail.
func plainError(kind string, err error) string {
	e, ok := models.AsError(err)
	switch {
	case kind == "ollama" && ok && e.Code == models.CodeUnavailable:
		return "it is not running; start it with `ollama serve` or the Ollama app"
	case ok && e.Code == models.CodeAuthFailed:
		return "the key in .env was not accepted"
	case ok && e.Code == models.CodeRateLimited:
		return "it asked us to slow down; try again in a minute"
	case ok:
		return e.Message
	}
	return err.Error()
}
