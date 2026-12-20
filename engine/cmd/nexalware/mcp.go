package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

const mcpUsage = `usage: nexalware agentos mcp <command>

  tools [name]                 every tool of a server: whether agents get it and whether it asks first
  check [name]                 check servers: the program, its download, the keys and the connection
  install -- <start command>   show what a server downloads, ask, then download it and start it once
  sign-in [name]               sign in to a server on the internet in your browser, once
  sign-ins                     list the sign-ins this engine keeps (never their tokens)
  sign-out <name or url>       remove your sign-in [--user ada] [--shared] [--all-users]

Name a server from mcp.json in this folder, or give it here:
  --url https://example.com/mcp [--header "Authorization: Bearer {TOKEN_NAME}"]
  -- npx @modelcontextprotocol/server-filesystem ~/notes   (with --secret VAR=NAME_IN_ENV)
  --name github   a name for it, shown in sign-ins
Signing in to services that do not let apps register themselves, such as GitHub and Slack:
  --app-id GITHUB_APP_ID --app-secret GITHUB_APP_SECRET   (names of variables in .env)
  --permission repo --permission read:org                 (what signing in asks for)
Whose account: yours (user "me") unless you say
  --user ada      another user of your app
  --shared        one account for everyone (each_user_has_own_account=False)
Other settings: --file mcp.json

Examples:
  nexalware agentos mcp check
  nexalware agentos mcp tools github
  nexalware agentos mcp tools --url https://api.githubcopilot.com/mcp/ --header "Authorization: Bearer {GITHUB_TOKEN}"
  nexalware agentos mcp install -- npx @modelcontextprotocol/server-filesystem ~/notes
  nexalware agentos mcp sign-in --name github --url https://api.githubcopilot.com/mcp/ \
      --app-id GITHUB_APP_ID --app-secret GITHUB_APP_SECRET --permission repo`

// terminalUser is the user the command signs in as, the same as in the examples' Labels(user="me").
const terminalUser = "me"

// mcpInspectTime is how long inspecting one server may take: starting it, then listing its tools.
const mcpInspectTime = 2 * time.Minute

// pairs is a flag given any number of times, e.g. --header "A: b" --header "C: d".
type pairs []string

// String shows the values given.
func (p *pairs) String() string {
	return strings.Join(*p, ", ")
}

// Set adds one value.
func (p *pairs) Set(v string) error {
	*p = append(*p, v)
	return nil
}

// mcpCommand runs nexalware agentos mcp.
func mcpCommand(args []string) error {
	if len(args) == 0 {
		fail(mcpUsage)
	}
	switch args[0] {
	case "tools":
		return mcpTools(args[1:], os.Stdout)
	case "check":
		return mcpCheck(args[1:], os.Stdout)
	case "install":
		return mcpInstall(args[1:], termui.New(false))
	case "sign-in":
		return mcpSignIn(args[1:], os.Stdout)
	case "sign-ins":
		return mcpSignIns(os.Stdout)
	case "sign-out":
		return mcpSignOut(args[1:], os.Stdout)
	case "help", "-h", "--help":
		fmt.Println(mcpUsage)
		return nil
	}
	fail(mcpUsage)
	return nil
}

// mcpChoice is which servers a command is about, from its flags.
//
// Fields:
//
//	servers: The servers named, or every server in the file when none was named.
//	user: Whose account, for servers where each user has their own.
//	asked: The user was named with --user, so keys in .env are not used for them.
//	shared: One account for everyone.
type mcpChoice struct {
	servers []tools.MCPServer
	user    string
	asked   bool
	shared  bool
}

// chooseServers reads the flags shared by tools and check; all means every server in mcp.json when
// none is named.
func chooseServers(name string, args []string, all bool) (mcpChoice, error) {
	flags := flag.NewFlagSet("mcp "+name, flag.ContinueOnError)
	file := flags.String("file", "mcp.json", "the mcp.json file to read servers from")
	url := flags.String("url", "", "a server on the internet")
	user := flags.String("user", "", "whose account, for servers where each user has their own; yours when empty")
	shared := flags.Bool("shared", false, "one account for everyone")
	serverName := flags.String("name", "server", "a name for the server given with --url or after --")
	appID := flags.String("app-id", "", "for --url: the variable in .env with the id of your app registered with its sign-in service")
	appSecret := flags.String("app-secret", "", "for --url: the variable in .env with that app's secret")
	var headers, secrets, permissions pairs
	flags.Var(&permissions, "permission", `for --url: one permission signing in asks for, e.g. "repo"; repeat for more`)
	flags.Var(&headers, "header", `a header for --url, e.g. "Authorization: Bearer {TOKEN_NAME}"`)
	flags.Var(&secrets, "secret", "a key for a program: VAR=NAME_IN_ENV")
	var command []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, command = args[:i], args[i+1:]
	}
	var named []string
	for {
		if err := flags.Parse(args); err != nil {
			return mcpChoice{}, shownError{err}
		}
		if flags.NArg() == 0 {
			break
		}
		named = append(named, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if *user != "" && *shared {
		return mcpChoice{}, errors.New("give --user or --shared, not both")
	}
	choice := mcpChoice{user: cmp.Or(*user, terminalUser), asked: *user != "", shared: *shared}
	switch {
	case *url != "" || len(command) > 0:
		if len(named) > 0 {
			return choice, errors.New("name a server from mcp.json, or give --url or a start command, not both")
		}
		server := tools.MCPServer{Name: *serverName, URL: *url, StartCommand: command, SignInAppID: *appID,
			SignInAppSecret: *appSecret, SignInPermissions: permissions}
		if *url != "" && len(command) > 0 {
			return choice, errors.New("give either --url or a start command after --, not both")
		}
		for _, h := range headers {
			key, value, ok := strings.Cut(h, ":")
			if !ok {
				return choice, fmt.Errorf(`--header %q: write it as "Name: value"`, h)
			}
			if server.Headers == nil {
				server.Headers = map[string]string{}
			}
			server.Headers[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
		for _, s := range secrets {
			variable, envName, ok := strings.Cut(s, "=")
			if !ok {
				return choice, fmt.Errorf("--secret %q: write it as VAR=NAME_IN_ENV", s)
			}
			if server.Secrets == nil {
				server.Secrets = map[string]string{}
			}
			server.Secrets[variable] = envName
		}
		choice.servers = []tools.MCPServer{server}
		return choice, nil
	case len(headers) > 0 || len(secrets) > 0 || len(permissions) > 0 || *appID != "" || *appSecret != "":
		return choice, errors.New("--header, --secret, --permission, --app-id and --app-secret are for a server given with --url or after --; in mcp.json, write them in the file")
	}
	inFile, err := tools.LoadMCPFile(*file)
	if err != nil {
		return choice, fmt.Errorf("%w.\n\nName a server with --url https://... or after --, e.g.\n  nexalware agentos mcp %s -- npx @modelcontextprotocol/server-filesystem ~/notes", err, name)
	}
	if len(named) == 0 {
		if !all && len(inFile) != 1 {
			return choice, fmt.Errorf("%s has %d servers; name one, e.g. nexalware agentos mcp %s %s", *file, len(inFile), name, serverNames(inFile)[0])
		}
		choice.servers = inFile
		return choice, nil
	}
	for _, n := range named {
		i := indexOfServer(inFile, n)
		if i < 0 {
			return choice, fmt.Errorf("%s has no server %q; it has: %s", *file, n, strings.Join(serverNames(inFile), ", "))
		}
		choice.servers = append(choice.servers, inFile[i])
	}
	return choice, nil
}

// serverNames lists the servers' names.
func serverNames(servers []tools.MCPServer) []string {
	out := make([]string, 0, len(servers))
	for _, s := range servers {
		out = append(out, s.Name)
	}
	if len(out) == 0 {
		out = append(out, "<name>")
	}
	return out
}

// indexOfServer finds a server by name.
func indexOfServer(servers []tools.MCPServer, name string) int {
	for i, s := range servers {
		if s.Name == name {
			return i
		}
	}
	return -1
}

// target is a server as the engine's InspectMcpServer takes it, in this folder. A server with keys in
// .env uses them, since their owner is at the keyboard.
func (c mcpChoice) target(s tools.MCPServer) *agentosv1.McpTarget {
	folder, _ := os.Getwd()
	shared := c.shared || (!c.asked && s.ReadsKeys())
	return &agentosv1.McpTarget{Name: s.Name, Folder: folder, User: c.user, Server: &agentosv1.McpServer{
		StartCommand: s.StartCommand, Url: s.URL, Secrets: s.Secrets, Headers: s.Headers,
		UseOnlyTheseTools: s.UseOnlyTheseTools, NeverUseTheseTools: s.NeverUseTheseTools, RunWithoutAsking: s.RunWithoutAsking,
		OneAccountForEveryone: shared, DownloadIfMissing: s.DownloadIfMissing, SecondsPerCall: s.SecondsPerCall,
		SignInAppId: s.SignInAppID, SignInAppSecret: s.SignInAppSecret, SignInPermissions: s.SignInPermissions,
	}}
}

// inspectServers asks the engine about servers; tests replace it.
var inspectServers = inspect

// inspect asks the engine about each server, in order.
func inspect(choice mcpChoice) ([]*agentosv1.InspectMcpServerResponse, error) {
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return nil, err
	}
	defer closeConn()
	var out []*agentosv1.InspectMcpServerResponse
	for _, s := range choice.servers {
		callCtx, cancel := context.WithTimeout(ctx, mcpInspectTime)
		got, err := client.InspectMcpServer(callCtx, &agentosv1.InspectMcpServerRequest{Target: choice.target(s)})
		cancel()
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, nil
}

// mcpTools prints every tool of one server.
func mcpTools(args []string, out io.Writer) error {
	choice, err := chooseServers("tools", args, false)
	if err != nil {
		return err
	}
	got, err := inspectServers(choice)
	if err != nil {
		return err
	}
	for i, res := range got {
		server := choice.servers[i]
		if len(res.GetTools()) > 0 {
			fmt.Fprintf(out, "The %s server has %d tools:\n\n", server.Name, len(res.GetTools()))
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "TOOL\tAGENTS GET IT\tASKS FIRST\tWHAT IT DOES")
			for _, t := range res.GetTools() {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.GetName(), yesNo(t.GetOffered()), yesNo(t.GetAsksFirst()), firstLine(t.GetDescription(), 70))
			}
			w.Flush()
			fmt.Fprintln(out, "\nThe model sees each as "+server.Name+"__<tool>. Choose them with use_only_these_tools, never_use_these_tools and run_without_asking.")
		}
		for _, p := range res.GetProblems() {
			fmt.Fprintln(out, "\n"+p)
		}
		if len(res.GetProblems()) > 0 {
			return shownError{errors.New("problems")}
		}
	}
	return nil
}

// mcpCheck checks servers and prints what is wrong, with steps.
func mcpCheck(args []string, out io.Writer) error {
	choice, err := chooseServers("check", args, true)
	if err != nil {
		return err
	}
	if len(choice.servers) == 0 {
		fmt.Fprintln(out, "mcp.json has no servers that are turned on.")
		return nil
	}
	got, err := inspectServers(choice)
	if err != nil {
		return err
	}
	failed := 0
	for i, res := range got {
		name := choice.servers[i].Name
		if len(res.GetProblems()) == 0 {
			offered := 0
			for _, t := range res.GetTools() {
				if t.GetOffered() {
					offered++
				}
			}
			fmt.Fprintf(out, "✓ %s is ready: agents get %d of its %d tools\n", name, offered, len(res.GetTools()))
			continue
		}
		failed++
		fmt.Fprintf(out, "✗ %s:\n", name)
		for _, p := range res.GetProblems() {
			fmt.Fprintln(out, indent(p, "  ")+"\n")
		}
	}
	if failed > 0 {
		return shownError{fmt.Errorf("%d servers have problems", failed)}
	}
	return nil
}

// mcpInstall shows what a start command downloads, asks, then downloads it by starting it once.
func mcpInstall(args []string, ui *termui.UI) error {
	flags := flag.NewFlagSet("mcp install", flag.ContinueOnError)
	yes := flags.Bool("yes", false, "download without asking")
	if err := flags.Parse(args); err != nil {
		return shownError{err}
	}
	command := flags.Args()
	if len(command) == 0 {
		fail("usage: nexalware agentos mcp install [--yes] -- <start command>\n\n  e.g. nexalware agentos mcp install -- npx @modelcontextprotocol/server-filesystem ~/notes")
	}
	what, from := tools.DownloadWhat(command)
	ui.Intro("Install an MCP server")
	if what != "" {
		ui.Line(fmt.Sprintf("This downloads %s, and what it needs, from %s.", what, from))
	} else {
		ui.Line("This runs the start command once with downloads allowed: " + strings.Join(command, " "))
	}
	ui.Line("It runs on this computer with your rights, like any program you install. Only install servers you trust.")
	if !*yes {
		if !ui.Interactive() {
			return errors.New("add --yes to download without being asked, or run this in a terminal")
		}
		ok, err := ui.Confirm("Download it now?", nil, "Yes, download it", "No", false)
		if err != nil {
			return err
		}
		if !ok {
			ui.Outro("Nothing was downloaded.")
			return nil
		}
	}
	spin := ui.Spin("Downloading and starting it once…")
	folder, _ := os.Getwd()
	count, err := tools.Install(context.Background(), command, folder)
	if err != nil {
		spin.Fail("It did not work")
		ui.Line(err.Error())
		return shownError{err}
	}
	spin.Done("Installed", fmt.Sprintf("it offers %d tools", count))
	ui.Outro("Agents can use it now. See its tools with: nexalware agentos mcp tools -- " + strings.Join(command, " "))
	return nil
}

// yesNo writes a bool as a word.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// firstLine is the first line of a text, at most n characters.
func firstLine(text string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return line
}

// indent puts prefix before every line of text that is not empty.
func indent(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}

// mcpSignIn signs in to one server on the internet: it opens the link in the browser and waits.
func mcpSignIn(args []string, out io.Writer) error {
	choice, err := chooseServers("sign-in", args, false)
	if err != nil {
		return err
	}
	server := choice.servers[0]
	if server.URL == "" {
		return fmt.Errorf("the %q server is a program on this computer; programs get their keys with secrets, not a sign-in", server.Name)
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	ctx, cancel := context.WithTimeout(ctx, 11*time.Minute)
	defer cancel()
	stream, err := client.SignInMcp(ctx, &agentosv1.SignInMcpRequest{Target: choice.target(server)})
	if err != nil {
		return err
	}
	for {
		event, err := stream.Recv()
		if err != nil {
			return err
		}
		if ask := event.GetAsk(); ask != nil {
			fmt.Fprintf(out, "Sign in to %s at %s. Opening your browser…\n\nIf it does not open, copy this link into it:\n%s\n\nWaiting up to 10 minutes…\n",
				ask.GetServer(), ask.GetSite(), ask.GetLink())
			_ = tools.OpenLink(ask.GetLink())
			continue
		}
		if done := event.GetDone(); done != nil {
			if done.GetAlready() {
				fmt.Fprintf(out, "You are already signed in to %s.\n", done.GetServer())
			} else {
				fmt.Fprintf(out, "✓ Signed in to %s. Agents can use it now.\n", done.GetServer())
			}
			return nil
		}
	}
}

// mcpSignIns lists the kept sign-ins.
func mcpSignIns(out io.Writer) error {
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	res, err := client.ListSignIns(ctx, &agentosv1.ListSignInsRequest{})
	if err != nil {
		return err
	}
	printSignIns(out, res.GetSignIns())
	return nil
}

// printSignIns writes sign-ins as a table.
func printSignIns(out io.Writer, list []*agentosv1.SignInInfo) {
	if len(list) == 0 {
		fmt.Fprintln(out, "No sign-ins yet. Agents ask people to sign in the first time they use a server that needs it.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVER\tUSER\tSIGNED IN\tADDRESS")
	for _, s := range list {
		user := s.GetUser()
		if user == "" {
			user = "(everyone)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.GetServer(), user, time.UnixMilli(s.GetSignedInMs()).Format("2006-01-02 15:04"), s.GetUrl())
	}
	w.Flush()
	fmt.Fprintln(out, "\nThey renew by themselves. Remove one with: nexalware agentos mcp sign-out <server>")
}

// mcpSignOut removes sign-ins to a server.
func mcpSignOut(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("mcp sign-out", flag.ContinueOnError)
	user := flags.String("user", "", "whose sign-in; your own when empty")
	shared := flags.Bool("shared", false, "the one account everyone shares")
	all := flags.Bool("all-users", false, "every user's sign-in to the server")
	var server string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		server, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return shownError{err}
	}
	if server == "" {
		fail("usage: nexalware agentos mcp sign-out <server name or url> [--user ada] [--shared] [--all-users]")
	}
	whose := cmp.Or(*user, terminalUser)
	if *shared {
		whose = ""
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	res, err := client.SignOut(ctx, &agentosv1.SignOutRequest{Server: server, User: whose, AllUsers: *all})
	if err != nil {
		return err
	}
	if res.GetRemoved() == 0 {
		fmt.Fprintf(out, "There was no sign-in to %s to remove. See them with: nexalware agentos mcp sign-ins\n", server)
		return nil
	}
	fmt.Fprintf(out, "✓ Signed out of %s (%d removed). The next run asks to sign in again.\n", server, res.GetRemoved())
	return nil
}
