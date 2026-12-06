package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/nexalware/nexalware-agentos/engine/internal/conformance"
)

const conformanceUsage = `usage: nexalware agentos conformance [-run text] [-v] [-scenarios dir] -- <runner command>

Checks that an SDK behaves as every Nexalware AgentOS SDK must. Each scenario gets its own
engine wired to fake providers, so nothing touches the network or costs money.

  -run text        only scenarios whose name contains text, e.g. stream
  -v               explain each scenario, and show engine and runner output on failure
  -scenarios dir   scenario files to use instead of the built-in ones

Example: nexalware agentos conformance -- python tests/conformance_runner.py`

// conformanceCommand runs the conformance suite against a runner.
func conformanceCommand(args []string) error {
	flags := flag.NewFlagSet("conformance", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintln(os.Stderr, conformanceUsage) }
	run := flags.String("run", "", "")
	verbose := flags.Bool("v", false, "")
	dir := flags.String("scenarios", "", "")
	flags.Parse(args)
	runner := flags.Args()
	if len(runner) == 0 {
		fail(conformanceUsage)
	}
	var scenarios fs.FS
	if *dir != "" {
		if info, err := os.Stat(*dir); err != nil || !info.IsDir() {
			return errors.New("-scenarios must be a directory of scenario files")
		}
		scenarios = os.DirFS(*dir)
	}
	_, err := conformance.Run(conformance.Options{
		Runner: runner, Scenarios: scenarios, Run: *run, Verbose: *verbose, Out: os.Stdout,
	})
	return err
}
