// Command embedded runs the AgentOS engine inside a Go program and asks it one question.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/nexalware/nexalware-agentos/engine"
	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

func main() {
	model := flag.String("model", "nexalware/small", "model or tier")
	flag.Parse()
	question := "Say hello in five words."
	if flag.NArg() > 0 {
		question = flag.Arg(0)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	e, err := engine.New(engine.Options{InProcess: true, Modules: []engine.Module{engine.Models()}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.Run(runCtx) }()
	if err := e.WaitReady(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	res, err := e.Client().Chat(ctx, &agentosv1.ChatRequest{
		Model: *model,
		Messages: []*agentosv1.Message{{
			Role:    agentosv1.Role_ROLE_USER,
			Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: question}}},
		}},
	})
	cancel()
	<-done
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Printf("%s\n[%s]\n", res.GetText(), res.GetModel())
}
