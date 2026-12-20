package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	defaultCallTime = 60 * time.Second
	maxCallTime     = 15 * time.Minute
)

// MCPServer is an MCP server an agent may use, as the developer set it up.
//
// Fields:
//
//	Name: The server's name; its tools reach the model as <Name>__<tool>.
//	StartCommand: A program on this computer and its arguments. Exactly one of StartCommand and URL.
//	URL: A server on the internet.
//	Secrets: For a program: its variable name, to the name of the variable in .env.
//	Headers: For a server on the internet: header name, to its value with {NAME} for variables in .env.
//	UseOnlyTheseTools, NeverUseTheseTools, RunWithoutAsking: The server's own tool names.
//	EachUserHasOwnAccount: Secrets come only from the run's user secrets or the user's sign-in.
//	DownloadIfMissing: npx, uvx and docker may download what the command needs.
//	SecondsPerCall: How long one call may take; 0 means 60.
//	SignInAppID, SignInAppSecret: Names in .env of an app registered with the server's sign-in service.
//	SignInPermissions: What signing in asks the person to allow (OAuth scopes); empty asks for what
//	  the server says it needs.
//	About: What it is for; empty uses its own description.
//	AlwaysShowTheseTools: Sent from the start.
type MCPServer struct {
	Name                  string
	StartCommand          []string
	URL                   string
	Secrets               map[string]string
	Headers               map[string]string
	UseOnlyTheseTools     []string
	NeverUseTheseTools    []string
	RunWithoutAsking      []string
	EachUserHasOwnAccount bool
	DownloadIfMissing     bool
	SecondsPerCall        float64
	SignInAppID           string
	SignInAppSecret       string
	SignInPermissions     []string
	About                 string
	AlwaysShowTheseTools  []string
}

// envName matches the name of a variable in .env.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// placeholder matches {NAME} in a header value.
var placeholder = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// check says, in plain words, what is wrong with how a server was set up.
func (m MCPServer) check() error {
	switch {
	case len(m.StartCommand) == 0 && m.URL == "":
		return errors.New("give either start_command (a program on this computer) or url (a server on the internet)")
	case len(m.StartCommand) > 0 && m.URL != "":
		return errors.New("give either start_command or url, not both")
	case len(m.StartCommand) > 0 && len(m.Headers) > 0:
		return errors.New("headers are for servers on the internet; a program gets its keys with secrets")
	case m.URL != "" && len(m.Secrets) > 0:
		return errors.New(`secrets are for programs on this computer; a server on the internet gets its keys with headers, e.g. {"Authorization": "Bearer {TOKEN_NAME}"}`)
	case m.SecondsPerCall < 0 || time.Duration(m.SecondsPerCall*float64(time.Second)) > maxCallTime:
		return fmt.Errorf("seconds_per_call must be between 1 and %d", int(maxCallTime.Seconds()))
	case (m.SignInAppID == "") != (m.SignInAppSecret == "") && m.SignInAppID == "":
		return errors.New("sign_in_app_secret needs sign_in_app_id too")
	}
	for variable, name := range m.Secrets {
		if !envName.MatchString(variable) || !envName.MatchString(name) {
			return fmt.Errorf("secrets: %q: %q is not a variable name; use letters, digits and _", variable, name)
		}
	}
	for _, name := range []string{m.SignInAppID, m.SignInAppSecret} {
		if name != "" && !envName.MatchString(name) {
			return fmt.Errorf("%q is not the name of a variable in .env", name)
		}
	}
	for _, p := range m.SignInPermissions {
		if p == "" || strings.ContainsAny(p, " \t\n,\"") {
			return fmt.Errorf("sign_in_permissions: %q is not one permission; give each as its own name, e.g. [\"repo\", \"read:org\"]", p)
		}
	}
	if m.URL == "" && len(m.SignInPermissions) > 0 {
		return errors.New("sign_in_permissions are for servers on the internet that you sign in to")
	}
	for _, list := range [][]string{m.UseOnlyTheseTools, m.NeverUseTheseTools, m.RunWithoutAsking, m.AlwaysShowTheseTools} {
		for i, name := range list {
			if strings.TrimSpace(name) == "" || slices.Contains(list[:i], name) {
				return fmt.Errorf("tool names must not be empty or repeated: %q", name)
			}
		}
	}
	for _, name := range m.UseOnlyTheseTools {
		if slices.Contains(m.NeverUseTheseTools, name) {
			return fmt.Errorf("%q is in both use_only_these_tools and never_use_these_tools", name)
		}
	}
	return nil
}

// ReadsKeys reports whether the server's settings name keys kept in .env.
func (m MCPServer) ReadsKeys() bool {
	for _, value := range m.Headers {
		if placeholder.MatchString(value) {
			return true
		}
	}
	return len(m.Secrets) > 0
}

// offers reports whether the agent gets the server's tool, after use_only_these_tools and
// never_use_these_tools.
func (m MCPServer) offers(tool string) bool {
	return (len(m.UseOnlyTheseTools) == 0 || slices.Contains(m.UseOnlyTheseTools, tool)) &&
		!slices.Contains(m.NeverUseTheseTools, tool)
}

// callTime is how long one call may take.
func (m MCPServer) callTime() time.Duration {
	if m.SecondsPerCall == 0 {
		return defaultCallTime
	}
	return max(time.Duration(m.SecondsPerCall*float64(time.Second)), time.Second)
}

// keys finds secrets by their name in .env: for a user with their own account only in the run's
// user secrets, otherwise there first and then in .env.
type keys struct {
	getenv  func(string) string
	user    string
	secrets map[string]string
	ownOnly bool
}

// lookup returns the value of a variable, or an error with steps to add it.
func (k keys) lookup(server, name string) (string, error) {
	if value, ok := k.secrets[name]; ok && value != "" {
		return value, nil
	}
	if k.ownOnly {
		who := "this user"
		if k.user != "" {
			who = "user " + k.user
		}
		details := fmt.Sprintf("%s uses each person's own account, but no %s was found for %s.\n\n"+
			"  - If each person has their own: pass it for this run with user_secrets={%q: ...}", server, name, who, name)
		if k.getenv != nil && k.getenv(name) != "" {
			details += fmt.Sprintf("\n  - If the %s in .env should be shared by everyone: set each_user_has_own_account=False", name)
		} else {
			details += fmt.Sprintf("\n  - If everyone should share one: add %s to .env and set each_user_has_own_account=False", name)
		}
		return "", accountProblem(server, details)
	}
	value := ""
	if k.getenv != nil {
		value = k.getenv(name)
	}
	if value == "" {
		return "", fmt.Errorf("the %q server needs %s, which is not in .env.\n\n"+
			"  1. Open the .env file in the folder the engine runs in\n"+
			"  2. Add a line: %s=your-key-here\n"+
			"  3. Run your program again", server, name, name)
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("%s in .env has a line break in it; keys must be on one line", name)
	}
	return value, nil
}

// accountProblem is a server this person cannot use because the app did not say which account is theirs.
func accountProblem(server, details string) error {
	return &SetupProblem{Details: details, ForPerson: fmt.Sprintf("I can't use %s for you yet, because this app has not set up your "+
		"account for it. Nothing was done. Please tell the person who made this app.", server)}
}

// env returns a program's secrets as variables.
func (k keys) env(m MCPServer) (map[string]string, error) {
	out := map[string]string{}
	for variable, name := range m.Secrets {
		value, err := k.lookup(m.Name, name)
		if err != nil {
			return nil, err
		}
		out[variable] = value
	}
	return out, nil
}

// headers returns a server's headers with every {NAME} filled in.
func (k keys) headers(m MCPServer) (map[string]string, error) {
	out := map[string]string{}
	for header, template := range m.Headers {
		if strings.TrimSpace(header) == "" || strings.ContainsAny(header, ": \r\n") {
			return nil, fmt.Errorf("headers: %q is not a header name", header)
		}
		var failed error
		value := placeholder.ReplaceAllStringFunc(template, func(match string) string {
			found, err := k.lookup(m.Name, match[1:len(match)-1])
			if err != nil && failed == nil {
				failed = err
			}
			return found
		})
		if failed != nil {
			return nil, failed
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("headers: %q must be on one line", header)
		}
		out[header] = value
	}
	return out, nil
}

// expandHome writes ~ and ~/… in a start command's arguments as the home folder.
func expandHome(args []string) []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return args
	}
	out := make([]string, len(args))
	for i, a := range args {
		switch {
		case a == "~":
			out[i] = home
		case strings.HasPrefix(a, "~/"):
			out[i] = filepath.Join(home, a[2:])
		default:
			out[i] = a
		}
	}
	return out
}
