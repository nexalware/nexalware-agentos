package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nexalware/nexalware-agentos/engine/internal/drivercheck"
	"github.com/nexalware/nexalware-agentos/engine/internal/drivertemplate"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

// driverGoVersion is the go line of generated drivers; it matches the engine's go.mod.
const driverGoVersion = "1.27.4"

const driverUsage = `usage: nexalware agentos driver <command>

  new <name> [-kind model|tool] [-dir path] [-module path]
                 create a working driver project to start from
  test [-kind model|tool] [-secret NAME]... [-model m] [-run text] [-v] -- <driver command>
                 check that a driver follows the driver protocol`

const driverNewUsage = `usage: nexalware agentos driver new <name> [-kind model|tool] [-dir path] [-module path]

Creates a Go project for a driver, ready to build and test: a model driver serves one echo
model; a tool driver gives agents one tool that tells the time in a city.

  -kind model     what the driver provides: model (default) adds models, tool gives agents tools
  -dir path       where to create it; default ./<name>
  -module path    its Go module path; default example.com/<name>
  -engine path    build against a local AgentOS engine checkout, for developing AgentOS itself`

const driverTestUsage = `usage: nexalware agentos driver test [-kind model|tool] [-secret NAME]... [-model m] [-run text] [-v] -- <driver command>

Starts a driver the way the engine does, with only the listed secrets in its environment,
and checks the handshake, health and shutdown. For a model driver it also checks models,
chat, streaming and voice, with a few small calls to its models. For a tool driver it checks
its tools, and calls only a tool that changes and touches nothing.

  -kind model    what the driver provides: model (default) or tool
  -secret NAME   pass this variable from the environment or .env; repeat for each
  -model m       the chat model to call; default the first one the driver lists
  -run text      only checks whose name contains text, e.g. chat
  -v             show the driver's output when a check fails

Examples:
  nexalware agentos driver test -secret ACME_API_KEY -- ./acme-llm
  nexalware agentos driver test -kind tool -- ./weather`

// driverCommand runs nexalware agentos driver new or test.
func driverCommand(args []string) error {
	if len(args) == 0 {
		fail(driverUsage)
	}
	switch args[0] {
	case "new":
		return driverNew(args[1:])
	case "test":
		return driverTest(args[1:])
	case "help", "-h", "--help":
		fmt.Println(driverUsage)
		return nil
	}
	fail(driverUsage)
	return nil
}

// driverNew creates a driver project. The name may come before or after the flags.
func driverNew(args []string) error {
	flags := flag.NewFlagSet("driver new", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintln(os.Stderr, driverNewUsage) }
	kind := flags.String("kind", "model", "")
	dir := flags.String("dir", "", "")
	module := flags.String("module", "", "")
	engine := flags.String("engine", "", "")
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	flags.Parse(args)
	if name == "" && flags.NArg() == 1 {
		name = flags.Arg(0)
	} else if flags.NArg() > 0 || name == "" {
		fail(driverNewUsage)
	}
	opts := drivertemplate.Options{Name: name, Kind: *kind, Dir: *dir, Module: *module, GoVersion: driverGoVersion}
	if opts.Dir == "" {
		opts.Dir = name
	}
	if *engine != "" {
		path, err := filepath.Abs(*engine)
		if err != nil {
			return err
		}
		sum, err := os.ReadFile(filepath.Join(path, "go.sum"))
		if err != nil {
			return errors.New("-engine must be the engine directory of an AgentOS checkout, containing go.mod and go.sum")
		}
		opts.EnginePath, opts.EngineSum = path, sum
	}
	if err := drivertemplate.Generate(opts); err != nil {
		return err
	}
	fmt.Printf("created %s\n\nnext:\n", opts.Dir)
	fmt.Printf("  cd %s\n", opts.Dir)
	fmt.Println("  go mod tidy                 # downloads the driver kit")
	fmt.Printf("  go build -o %s .\n", programName(name))
	kindFlag := ""
	if *kind != "model" {
		kindFlag = "-kind " + *kind + " "
	}
	fmt.Printf("  nexalware agentos driver test %s-- ./%s\n\n", kindFlag, name)
	fmt.Println("README.md shows how to add it to nexalware.toml.")
	return nil
}

// secretNames collects repeated -secret flags.
type secretNames []string

// String lists the names.
func (s *secretNames) String() string { return strings.Join(*s, ",") }

// Set adds one name.
func (s *secretNames) Set(name string) error {
	*s = append(*s, name)
	return nil
}

// driverTest runs the driver checks against a driver program.
func driverTest(args []string) error {
	flags := flag.NewFlagSet("driver test", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintln(os.Stderr, driverTestUsage) }
	var names secretNames
	flags.Var(&names, "secret", "")
	model := flags.String("model", "", "")
	kind := flags.String("kind", "model", "")
	run := flags.String("run", "", "")
	verbose := flags.Bool("v", false, "")
	flags.Parse(args)
	command := flags.Args()
	if len(command) == 0 {
		fail(driverTestUsage)
	}
	secrets := map[string]string{}
	for _, name := range names {
		value, err := kernel.Secret(os.Getenv, name)
		if err != nil {
			return err
		}
		if value == "" {
			return fmt.Errorf("-secret %s is not set in the environment or .env", name)
		}
		secrets[name] = value
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	_, err = drivercheck.Run(context.Background(), drivercheck.Options{
		Kind: *kind, Command: command, Dir: dir, Secrets: secrets, Model: *model, Run: *run, Verbose: *verbose, Out: os.Stdout,
	})
	return err
}

// programName is the file go build should write for a driver: Windows runs only programs ending in .exe.
func programName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
