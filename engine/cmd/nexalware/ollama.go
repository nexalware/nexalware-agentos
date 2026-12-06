package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

const ollamaUsage = `usage: nexalware agentos ollama <command>

  status                   is Ollama running, and which catalog models are installed
  install [-yes]           install Ollama with its official installer, after you confirm
  pull [model ...]         download models; without names, the catalog's missing ones`

// ollamaServer is one configured Ollama provider and the catalog models it serves.
type ollamaServer struct {
	name    string
	baseURL string
	admin   *models.OllamaAdmin
	models  []string
}

// ollamaCommand runs one nexalware agentos ollama command.
func ollamaCommand(args []string) error {
	if len(args) == 0 {
		fail(ollamaUsage)
	}
	switch args[0] {
	case "status":
		return ollamaStatus()
	case "install":
		return ollamaInstall(args[1:])
	case "pull":
		return ollamaPull(args[1:])
	case "help", "-h", "--help":
		fmt.Println(ollamaUsage)
		return nil
	}
	fail(ollamaUsage)
	return nil
}

// ollamaServers reads nexalware.toml, .env and the catalog for the configured Ollama providers.
func ollamaServers() ([]ollamaServer, error) {
	resolved, catalog, err := models.ReadConfigured(kernel.Files{Config: "nexalware.toml", Env: ".env", Base: environment()}, otherModules()...)
	if err != nil {
		return nil, err
	}
	client := &http.Client{}
	var servers []ollamaServer
	for _, p := range resolved.Providers {
		if p.Kind != "ollama" {
			continue
		}
		admin := models.NewOllamaAdmin(p, client)
		servers = append(servers, ollamaServer{name: p.Name, baseURL: p.BaseURL, admin: admin, models: models.OllamaModels(catalog, p.Name)})
	}
	if len(servers) == 0 {
		return nil, errors.New("Ollama is not set up: install it with `nexalware agentos ollama install`, " +
			"then set OLLAMA_BASE_URL in .env, e.g. http://127.0.0.1:11434/v1")
	}
	return servers, nil
}

// installed asks one server for its models, explaining how to start Ollama when it does not answer.
func (s ollamaServer) installed(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	installed, err := s.admin.Installed(ctx)
	if err != nil {
		return nil, fmt.Errorf("Ollama is not answering at %s; start it with `ollama serve` or the Ollama app", s.baseURL)
	}
	return installed, nil
}

// ollamaStatus prints each Ollama server's state and its catalog models.
func ollamaStatus() error {
	servers, err := ollamaServers()
	if err != nil {
		return err
	}
	ctx := context.Background()
	for _, s := range servers {
		installed, err := s.installed(ctx)
		if err != nil {
			fmt.Printf("%s: %s\n", s.name, err)
			continue
		}
		version, _ := s.admin.Version(ctx)
		fmt.Printf("%s: Ollama %s at %s\n", s.name, version, s.baseURL)
		missing := 0
		for _, m := range s.models {
			state := "installed"
			if !installed[m] {
				state, missing = "not installed", missing+1
			}
			fmt.Printf("  %-40s %s\n", s.name+"/"+m, state)
		}
		if missing > 0 {
			fmt.Println("  Missing models are skipped. Download them with: nexalware agentos ollama pull")
		}
	}
	return nil
}

// ollamaInstall runs Ollama's official installer for this system after the user confirms.
func ollamaInstall(args []string) error {
	flags := flag.NewFlagSet("install", flag.ExitOnError)
	yes := flags.Bool("yes", false, "do not ask for confirmation")
	flags.Parse(args)
	if path, err := exec.LookPath("ollama"); err == nil {
		fmt.Printf("Ollama is already installed at %s.\n", path)
		return nil
	}
	command, after := installCommand()
	if command == nil {
		fmt.Println(after)
		return nil
	}
	fmt.Printf("This installs Ollama with its official installer:\n\n  %s\n\n", strings.Join(command, " "))
	if !*yes && !confirm("Run it?") {
		fmt.Println("Nothing installed.")
		return nil
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the Ollama installer failed: %w", err)
	}
	fmt.Println("\n" + after)
	return nil
}

// installCommand returns the official install command for this system and what to do next,
// or no command and instructions when only a manual download is available.
func installCommand() ([]string, string) {
	next := "Then set OLLAMA_BASE_URL=http://127.0.0.1:11434/v1 in .env and download models with: nexalware agentos ollama pull"
	_, brewErr := exec.LookPath("brew")
	_, wingetErr := exec.LookPath("winget")
	switch {
	case runtime.GOOS == "linux":
		return []string{"sh", "-c", "curl -fsSL https://ollama.com/install.sh | sh"}, "Ollama is installed and running. " + next
	case runtime.GOOS == "darwin" && brewErr == nil:
		return []string{"brew", "install", "ollama"}, "Start it with: brew services start ollama\n" + next
	case runtime.GOOS == "windows" && wingetErr == nil:
		return []string{"winget", "install", "--id", "Ollama.Ollama", "-e"}, "Ollama starts with Windows. " + next
	}
	return nil, "Download Ollama from https://ollama.com/download, install it and open it once.\n" + next
}

// confirm asks a yes/no question on the terminal; anything but y or yes is no.
func confirm(question string) bool {
	fmt.Printf("%s [y/N] ", question)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

// ollamaPull downloads the named models, or each server's missing catalog models, showing progress.
func ollamaPull(names []string) error {
	servers, err := ollamaServers()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	serverNames := make([]string, len(servers))
	for i, s := range servers {
		serverNames[i] = s.name
	}
	pulled := 0
	for _, s := range servers {
		installed, err := s.installed(ctx)
		if err != nil {
			return err
		}
		wanted := s.wanted(names, serverNames)
		for _, model := range wanted {
			if installed[model] {
				fmt.Printf("%s/%s is already installed\n", s.name, model)
				continue
			}
			if err := pullOne(ctx, s, model); err != nil {
				return err
			}
			pulled++
		}
	}
	if pulled > 0 {
		fmt.Println("The engine uses new models within 10 seconds; no restart needed.")
	} else if len(names) == 0 {
		fmt.Println("Every catalog model is installed.")
	}
	return nil
}

// wanted picks the models to pull on this server: its catalog models, or the named ones meant
// for it. A name goes to the server its prefix names, otherwise to the first server, so Ollama
// names with slashes such as hf.co/org/model stay whole.
func (s ollamaServer) wanted(names, serverNames []string) []string {
	if len(names) == 0 {
		return s.models
	}
	var out []string
	for _, name := range names {
		provider, model, _ := strings.Cut(name, "/")
		if !slices.Contains(serverNames, provider) {
			provider, model = serverNames[0], name
		}
		if provider == s.name && !slices.Contains(out, model) {
			out = append(out, model)
		}
	}
	return out
}

// pullOne downloads one model, rewriting a single progress line.
func pullOne(ctx context.Context, s ollamaServer, model string) error {
	label := s.name + "/" + model
	last := time.Time{}
	err := s.admin.PullWithProgress(ctx, model, func(p models.PullProgress) {
		if time.Since(last) < 200*time.Millisecond && p.Status != "success" {
			return
		}
		last = time.Now()
		line := fmt.Sprintf("%s: %s", label, p.Status)
		if p.Total > 0 {
			line = fmt.Sprintf("%s: downloading %d%% of %s", label, p.Completed*100/p.Total, size(p.Total))
		}
		fmt.Printf("\r%-72s", line)
	})
	fmt.Println()
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("download of %s stopped; run the command again to resume", label)
		}
		return fmt.Errorf("could not download %s: %s", label, describe(err))
	}
	fmt.Printf("%s is ready\n", label)
	return nil
}

// size formats a byte count, e.g. "3.3 GB".
func size(bytes int64) string {
	switch {
	case bytes >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	case bytes >= 1e6:
		return fmt.Sprintf("%.0f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%d KB", bytes/1e3)
}

// environment returns the process environment as a map.
func environment() map[string]string {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			env[name] = value
		}
	}
	return env
}
