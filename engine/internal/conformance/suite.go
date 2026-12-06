package conformance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/conformance"
)

const (
	stepTimeout  = 30 * time.Second
	settleWithin = 3 * time.Second
)

// Options configures one run of the suite.
//
// Fields:
//
//	Runner: The runner command and its arguments.
//	Scenarios: Where scenario files live; nil means the built-in ones.
//	Run: Only scenarios whose name contains this text run; empty runs all.
//	Verbose: Print each scenario's about text, and runner and engine output on failure.
//	Out: Where the report goes.
type Options struct {
	Runner    []string
	Scenarios fs.FS
	Run       string
	Verbose   bool
	Out       io.Writer
}

// Status is how one scenario ended.
type Status string

const (
	Pass Status = "PASS"
	Fail Status = "FAIL"
	Skip Status = "SKIP"
)

// Result is the outcome of one scenario.
//
// Fields:
//
//	Name: The scenario's name.
//	Status: Pass, Fail or Skip.
//	Problems: Why it failed, or why it was skipped.
//	Duration: How long it took.
type Result struct {
	Name     string
	Status   Status
	Problems []string
	Duration time.Duration
}

// scenario is one entry in a scenario file.
type scenario struct {
	Name           string     `json:"name"`
	About          string     `json:"about"`
	Engine         engineSpec `json:"engine"`
	Steps          []step     `json:"steps"`
	ExpectUsage    *[]any     `json:"expect_usage"`
	ExpectUpstream *[]any     `json:"expect_upstream"`
}

// step is one call the runner makes and what it must return.
type step struct {
	Action string         `json:"action"`
	Params map[string]any `json:"params"`
	Expect struct {
		Result any `json:"result"`
		Error  any `json:"error"`
	} `json:"expect"`
}

// Run runs the matching scenarios against the runner and reports each; it returns an error
// if any scenario failed or none ran.
func Run(opts Options) ([]Result, error) {
	if len(opts.Runner) == 0 {
		return nil, errors.New("no runner command given")
	}
	if opts.Scenarios == nil {
		opts.Scenarios = conformance.Scenarios
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	scenarios, err := load(opts.Scenarios)
	if err != nil {
		return nil, err
	}
	var results []Result
	counts := map[Status]int{}
	for _, sc := range scenarios {
		if opts.Run != "" && !strings.Contains(sc.Name, opts.Run) {
			continue
		}
		started := time.Now()
		result := runScenario(sc, opts)
		result.Duration = time.Since(started)
		results = append(results, result)
		counts[result.Status]++
		report(opts, sc, result)
	}
	fmt.Fprintf(opts.Out, "\n%d passed, %d failed, %d skipped\n", counts[Pass], counts[Fail], counts[Skip])
	switch {
	case len(results) == 0:
		return results, fmt.Errorf("no scenario matches %q", opts.Run)
	case counts[Fail] > 0:
		return results, fmt.Errorf("%d of %d scenarios failed", counts[Fail], len(results))
	case counts[Pass] == 0:
		return results, errors.New("every scenario was skipped; the runner supports none of their actions")
	}
	return results, nil
}

// load reads every scenario file, in name order, and refuses duplicate or empty scenarios.
func load(files fs.FS) ([]scenario, error) {
	names, err := fs.Glob(files, "scenarios/*.json")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		names, _ = fs.Glob(files, "*.json")
	}
	if len(names) == 0 {
		return nil, errors.New("no scenario files found")
	}
	seen := map[string]bool{}
	var all []scenario
	for _, name := range names {
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		var list []scenario
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&list); err != nil {
			return nil, fmt.Errorf("%s: %w", path.Base(name), err)
		}
		for _, sc := range list {
			if sc.Name == "" || len(sc.Steps) == 0 {
				return nil, fmt.Errorf("%s: every scenario needs a name and at least one step", path.Base(name))
			}
			if seen[sc.Name] {
				return nil, fmt.Errorf("%s: scenario %q appears twice", path.Base(name), sc.Name)
			}
			seen[sc.Name] = true
			all = append(all, sc)
		}
	}
	return all, nil
}

// runScenario runs one scenario with its own fake providers, engine, runner and directory.
func runScenario(sc scenario, opts Options) (result Result) {
	result = Result{Name: sc.Name}
	fail := func(format string, args ...any) Result {
		result.Status = Fail
		result.Problems = append(result.Problems, fmt.Sprintf(format, args...))
		return result
	}
	dir, err := os.MkdirTemp("", "nexalware-conformance-")
	if err != nil {
		return fail("cannot make a directory: %v", err)
	}
	defer os.RemoveAll(dir)
	engineDir, runnerDir := filepath.Join(dir, "engine"), filepath.Join(dir, "runner")
	for _, d := range []string{engineDir, runnerDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return fail("cannot make a directory: %v", err)
		}
	}

	fake := newFakeProviders()
	defer fake.close()
	engine, err := startEngine(sc.Engine, fake, engineDir)
	if err != nil {
		return fail("cannot start the engine: %v", err)
	}
	defer func() {
		if err := engine.stop(); err != nil {
			result.Status = Fail
			result.Problems = append(result.Problems, fmt.Sprintf("the engine stopped with an error: %v", err))
		}
		if result.Status == Fail && opts.Verbose {
			result.Problems = append(result.Problems, "engine log:\n"+engine.logs.tail(20))
		}
	}()

	run, err := startRunner(opts.Runner, runnerDir, engine.address, sc.Engine.RunnerToken, stepTimeout)
	if err != nil {
		return fail("%v", err)
	}
	defer func() {
		run.close()
		if result.Status == Fail && opts.Verbose {
			if tail := run.stderr.tail(20); tail != "" {
				result.Problems = append(result.Problems, "runner stderr:\n"+tail)
			}
		}
	}()

	supported, err := describe(run)
	if err != nil {
		return fail("describe: %v", err)
	}
	for _, s := range sc.Steps {
		if !slices.Contains(supported, s.Action) {
			result.Status = Skip
			result.Problems = append(result.Problems, fmt.Sprintf("the runner does not support %q", s.Action))
			return result
		}
	}

	for i, s := range sc.Steps {
		where := fmt.Sprintf("step %d (%s)", i+1, s.Action)
		got, err := run.call(s.Action, s.Params)
		if err != nil {
			return fail("%s: %v", where, err)
		}
		for _, problem := range checkStep(s, got) {
			result.Problems = append(result.Problems, where+": "+problem)
		}
	}
	if sc.ExpectUsage != nil {
		for _, problem := range settle(*sc.ExpectUsage, engine.usage, "usage") {
			result.Problems = append(result.Problems, problem)
		}
	}
	if sc.ExpectUpstream != nil {
		for _, problem := range settle(*sc.ExpectUpstream, fake.recorded, "upstream") {
			result.Problems = append(result.Problems, problem)
		}
	}
	if len(result.Problems) > 0 {
		result.Status = Fail
	} else {
		result.Status = Pass
	}
	return result
}

// describe asks the runner which actions it supports.
func describe(run *runner) ([]string, error) {
	got, err := run.call("describe", map[string]any{})
	if err != nil {
		return nil, err
	}
	if got.Error != nil {
		return nil, fmt.Errorf("the runner answered with an error: %s", got.Error.Code)
	}
	var about struct {
		SDK     string   `json:"sdk"`
		Version string   `json:"version"`
		Actions []string `json:"actions"`
	}
	if err := json.Unmarshal(got.Result, &about); err != nil || about.SDK == "" || len(about.Actions) == 0 {
		return nil, errors.New("the result must have sdk, version and a non-empty actions list")
	}
	return about.Actions, nil
}

// checkStep compares one reply with what the step expects.
func checkStep(s step, got reply) []string {
	if s.Expect.Error != nil {
		if got.Error == nil {
			return []string{fmt.Sprintf("want error %s, got result %.300s", show(s.Expect.Error), got.Result)}
		}
		return match(s.Expect.Error, map[string]any{"code": got.Error.Code, "message": got.Error.Message}, "error")
	}
	if got.Error != nil {
		return []string{fmt.Sprintf("want a result, got error %s: %s", got.Error.Code, got.Error.Message)}
	}
	if s.Expect.Result == nil {
		return nil
	}
	var actual any
	if err := json.Unmarshal(got.Result, &actual); err != nil {
		return []string{"the result is not valid JSON"}
	}
	return match(s.Expect.Result, actual, "result")
}

// settle matches records that may still be arriving, retrying briefly before reporting.
func settle(expected []any, records func() []any, name string) []string {
	deadline := time.Now().Add(settleWithin)
	for {
		problems := match(any(expected), records(), name)
		if len(problems) == 0 || time.Now().After(deadline) {
			return problems
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// report prints one scenario's outcome.
func report(opts Options, sc scenario, result Result) {
	fmt.Fprintf(opts.Out, "%s  %s (%.2fs)\n", result.Status, sc.Name, result.Duration.Seconds())
	if opts.Verbose && sc.About != "" {
		fmt.Fprintf(opts.Out, "      %s\n", sc.About)
	}
	if result.Status == Pass {
		return
	}
	for _, problem := range result.Problems {
		fmt.Fprintf(opts.Out, "      %s\n", strings.ReplaceAll(problem, "\n", "\n        "))
	}
}
