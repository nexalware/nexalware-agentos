// Command nexalware-engine runs the Nexalware AgentOS engine as its own program.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nexalware/nexalware-agentos/engine"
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
	e, err := engine.New(engine.Options{Config: *configPath, EnvFile: *envFile, Listen: *listen, Logger: log, Version: version})
	if err == nil {
		err = e.Run(ctx)
	}
	if err != nil {
		log.Error("engine stopped", "error", err.Error())
		os.Exit(1)
	}
}
