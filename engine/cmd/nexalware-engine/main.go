// Command nexalware-engine runs the Nexalware AgentOS engine: it serves the AgentOS
// protocol on a Unix socket or TCP address with the models module.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nexalware/agentos/engine/internal/kernel"
	"github.com/nexalware/agentos/engine/internal/modules/models"
)

// version is set at release time with -ldflags.
var version = "0.1.0-dev"

func main() {
	configPath := flag.String("config", "nexalware.toml", "path to nexalware.toml; optional")
	envFile := flag.String("env-file", ".env", "file of provider keys; variables already set win")
	listen := flag.String("listen", "", "override engine.listen, e.g. unix:.nexalware/engine.sock or tcp:127.0.0.1:7233")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	engine := kernel.New(kernel.Options{
		Files:   kernel.Files{Config: *configPath, Env: *envFile, Listen: *listen, Base: environment()},
		Version: version,
		Modules: []kernel.Module{models.NewModule()},
		Log:     log,
	})
	if err := engine.Run(ctx); err != nil {
		log.Error("engine stopped", "error", err.Error())
		os.Exit(1)
	}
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
