// Command nexalware sets up a project and manages and talks to the AgentOS engine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/dotenv"
)

const productsText = `usage: nexalware <product> <command>

  agentos   the open-source agent OS: init, engine, chat, run, transcribe, speak, voices, models, actions, approvals, mcp, searxng, ollama, conformance, driver

Run nexalware agentos help for its commands.`

const usageText = `usage: nexalware agentos <command>

  init                     create .env and nexalware.toml, protect .env in .gitignore, start the engine
  engine start|stop|restart|status|logs
  chat [-model m] [-stream] [-system text] "prompt"
  run [-model m] [-instructions text] [-thread id] [-max-cost usd] [-timeout 2m] "task"
                           try an agent: it can lead crew agents, and shows its answer, steps and cost
  transcribe [-model m] [-language en] <audio file>
  speak [-model m] [-voice v[,v2...]] [-format wav] [-o file] "text"
  voices                   list every voice and whether it can be used now
  models                   list catalog models and which are usable
  models check [--yes]     find the models your providers offer now and choose which your app uses
  actions list|show|resolve   review sensitive tool calls and record what really happened
  approvals list|forget    see and remove what agents may always do without asking
  searxng install|start|stop|status|remove   free, private web search for agents (needs Docker)
  mcp tools|check|install|sign-in|sign-ins|sign-out
                           MCP servers: see their tools, check them, download them, sign in
  ollama status|install|pull   set up local models; nothing downloads unless you ask
  conformance -- <runner>  check that an SDK behaves as every SDK must
  driver new|test          create a driver, or check that one follows the driver protocol`

const maxMessageBytes = 64 << 20

// version is set at build time.
var version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		fail(productsText)
	}
	switch os.Args[1] {
	case "agentos":
		agentos(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Println(productsText)
	default:
		fail(productsText)
	}
}

// loadDotenv remembers the terminal's variables, then fills in unset ones from .env.
func loadDotenv() {
	terminalEnv = os.Environ()
	_ = dotenv.Load(".env")
}

// agentos runs one nexalware agentos command.
func agentos(args []string) {
	if len(args) == 0 {
		fail(usageText)
	}
	loadDotenv()
	var err error
	switch args[0] {
	case "init":
		err = initProject(args[1:])
	case "engine":
		err = engineCommand(args[1:])
	case "run":
		err = tryAgent(args[1:])
	case "chat":
		err = chat(args[1:])
	case "transcribe":
		err = transcribe(args[1:])
	case "speak":
		err = speak(args[1:])
	case "models":
		if len(args) > 1 && args[1] == "check" {
			err = checkModels(args[2:])
		} else {
			err = listModels(args[1:])
		}
	case "voices":
		err = listVoices(args[1:])
	case "actions":
		err = actionsCommand(args[1:])
	case "approvals":
		err = approvalsCommand(args[1:])
	case "searxng":
		err = searxngCommand(args[1:])
	case "mcp":
		err = mcpCommand(args[1:])
	case "ollama":
		err = ollamaCommand(args[1:])
	case "conformance":
		err = conformanceCommand(args[1:])
	case "driver":
		err = driverCommand(args[1:])
	case "help", "-h", "--help":
		fmt.Println(usageText)
	default:
		fail(usageText)
	}
	var shown shownError
	if errors.As(err, &shown) {
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", describe(err))
		os.Exit(1)
	}
}

// shownError is a failure the screen has already explained, so it only sets the exit status.
type shownError struct {
	error
}

// fail prints a message and exits with the usage status.
func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(2)
}

// engineAddress returns the address the engine was started on, or the default.
func engineAddress() string {
	if data, err := os.ReadFile(addressFile); err == nil {
		return strings.TrimSpace(string(data))
	}
	return defaultListen
}

// connect opens a client to the engine, adding the engine token if set.
func connect(address string) (agentosv1.EngineClient, context.Context, func(), error) {
	target := address
	if rest, ok := strings.CutPrefix(address, "tcp:"); ok {
		target = rest
	}
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessageBytes), grpc.MaxCallSendMsgSize(maxMessageBytes)))
	if err != nil {
		return nil, nil, nil, err
	}
	ctx := context.Background()
	if token := os.Getenv("NEXALWARE_ENGINE_TOKEN"); token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	return agentosv1.NewEngineClient(conn), ctx, func() { conn.Close() }, nil
}

// chat sends one prompt and prints the reply.
func chat(args []string) error {
	flags := flag.NewFlagSet("chat", flag.ExitOnError)
	model := flags.String("model", "nexalware/small", "model or tier")
	system := flags.String("system", "", "system prompt")
	stream := flags.Bool("stream", false, "stream the reply")
	maxTokens := flags.Int("max-tokens", 0, "output cap; 0 for the model default")
	flags.Parse(args)
	if flags.NArg() != 1 {
		fail(usageText)
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	req := &agentosv1.ChatRequest{Model: *model, Messages: messages(*system, flags.Arg(0))}
	if *maxTokens > 0 {
		limit := int32(*maxTokens)
		req.MaxTokens = &limit
	}
	if !*stream {
		res, err := client.Chat(ctx, req)
		if err != nil {
			return err
		}
		fmt.Printf("[%s%s]\n%s\n[%s; %d in / %d out tokens]\n", res.GetModel(), fallbackNote(res.GetFallback()),
			res.GetText(), res.GetFinishReason(), res.GetUsage().GetInputTokens(), res.GetUsage().GetOutputTokens())
		return nil
	}
	events, err := client.StreamChat(ctx, req)
	if err != nil {
		return err
	}
	for {
		event, err := events.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := event.GetEvent().(type) {
		case *agentosv1.ChatEvent_Started:
			fmt.Printf("[%s%s]\n", e.Started.GetModel(), fallbackNote(e.Started.GetFallback()))
		case *agentosv1.ChatEvent_Text:
			fmt.Print(e.Text.GetText())
		case *agentosv1.ChatEvent_Completed:
			fmt.Printf("\n[%s; %d in / %d out tokens]\n", e.Completed.GetFinishReason(),
				e.Completed.GetUsage().GetInputTokens(), e.Completed.GetUsage().GetOutputTokens())
		}
	}
}

// listModels prints the catalog with whether each model is usable.
func listModels([]string) error {
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	res, err := client.ListModels(ctx, &agentosv1.ListModelsRequest{})
	if err != nil {
		return err
	}
	for _, m := range res.GetModels() {
		state := "usable"
		if !m.GetUsable() {
			state = "provider not configured"
		}
		switch m.GetKind() {
		case "transcription":
			fmt.Printf("%-13s %-36s %-12s %s\n", "speech→text", m.GetModel(), "audio", state)
		case "speech":
			fmt.Printf("%-13s %-36s %-12s %s; voices %s\n", "text→speech", m.GetModel(),
				strings.Join(m.GetFormats(), "+"), state, strings.Join(m.GetVoices(), ", "))
		default:
			fmt.Printf("%-13s %-36s %-12s %s\n", m.GetTier(), m.GetModel(), strings.Join(m.GetInputs(), "+"), state)
		}
	}
	return nil
}

// messages builds the conversation for one prompt.
func messages(system, prompt string) []*agentosv1.Message {
	text := func(s string) []*agentosv1.ContentPart {
		return []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: s}}}
	}
	var out []*agentosv1.Message
	if system != "" {
		out = append(out, &agentosv1.Message{Role: agentosv1.Role_ROLE_SYSTEM, Content: text(system)})
	}
	return append(out, &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: text(prompt)})
}

// fallbackNote marks replies a fallback model produced.
func fallbackNote(fallback bool) string {
	if fallback {
		return ", fallback"
	}
	return ""
}

// describe prints a gRPC status as its message, with a hint when the engine is down.
func describe(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return err.Error()
	}
	if strings.Contains(st.Message(), "connect:") || strings.Contains(st.Message(), "no such file") {
		return "the engine is not running; start it with: nexalware agentos engine start"
	}
	return st.Message()
}
