package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

const (
	stateDir      = ".nexalware"
	pidFile       = ".nexalware/engine.pid"
	logFile       = ".nexalware/engine.log"
	addressFile   = ".nexalware/engine.addr"
	defaultListen = "unix:.nexalware/engine.sock"
	readyTimeout  = 15 * time.Second
	stopTimeout   = 10 * time.Second
)

// terminalEnv holds the variables set before this command read .env. The engine
// starts with only these, so it reads .env itself and later .env edits apply;
// nil means the engine inherits this process's variables.
var terminalEnv []string

// engineCommand runs nexalware agentos engine start|stop|restart|status|logs.
func engineCommand(args []string) error {
	if len(args) == 0 {
		fail(usageText)
	}
	switch args[0] {
	case "start":
		flags := flag.NewFlagSet("start", flag.ExitOnError)
		listen := flags.String("listen", defaultListen, "unix:<path> or tcp:<host>:<port>")
		flags.Parse(args[1:])
		return startEngine(*listen)
	case "stop":
		return stopEngine()
	case "restart":
		address := engineAddress()
		if err := stopEngine(); err != nil {
			return err
		}
		return startEngine(address)
	case "status":
		return printStatus()
	case "logs":
		flags := flag.NewFlagSet("logs", flag.ExitOnError)
		lines := flags.Int("n", 50, "number of lines")
		follow := flags.Bool("f", false, "keep printing new lines")
		flags.Parse(args[1:])
		return printLogs(*lines, *follow)
	}
	fail(usageText)
	return nil
}

// startEngine starts the engine in the background, waits until it answers and says so.
func startEngine(listen string) error {
	st, already, err := launchEngine(listen)
	if err != nil {
		return err
	}
	if already {
		fmt.Printf("engine already running (pid %d, %s)\n", st.GetPid(), st.GetListen())
		return nil
	}
	fmt.Printf("engine started (pid %d, %s)\n", st.GetPid(), listen)
	printProviders(st)
	return nil
}

// launchEngine starts the engine without printing; already is true when one was running.
func launchEngine(listen string) (*agentosv1.StatusResponse, bool, error) {
	if st, err := queryStatus(engineAddress()); err == nil {
		return st, true, nil
	}
	bin, err := enginePath()
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, false, err
	}
	logs, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, false, err
	}
	defer logs.Close()

	cmd := engineProcess(bin, listen)
	cmd.Stdout, cmd.Stderr = logs, logs
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, false, fmt.Errorf("cannot start %s: %w", bin, err)
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		return nil, false, err
	}
	if err := os.WriteFile(addressFile, []byte(listen), 0o600); err != nil {
		return nil, false, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			os.Remove(pidFile)
			return nil, false, fmt.Errorf("the engine stopped during startup: %s", lastLogLine())
		case <-time.After(200 * time.Millisecond):
		}
		if st, err := queryStatus(listen); err == nil {
			return st, false, nil
		}
	}
	return nil, false, fmt.Errorf("the engine did not answer within %s; see: nexalware agentos engine logs", readyTimeout)
}

// stopEngine stops the engine, forcing it after a timeout; it never signals an unrelated process.
func stopEngine() error {
	st, err := queryStatus(engineAddress())
	if err != nil {
		if pid, ok := recordedPid(); ok && alive(pid) {
			return fmt.Errorf("process %d is running but does not answer as the AgentOS engine, so it was not stopped; "+
				"see: nexalware agentos engine logs", pid)
		}
		os.Remove(pidFile)
		fmt.Println("engine is not running")
		return nil
	}
	pid := int(st.GetPid())
	if err := terminate(pid); err != nil {
		return err
	}
	for deadline := time.Now().Add(stopTimeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if !alive(pid) {
			os.Remove(pidFile)
			fmt.Printf("engine stopped (pid %d)\n", pid)
			return nil
		}
	}
	if err := kill(pid); err != nil {
		return err
	}
	os.Remove(pidFile)
	fmt.Printf("engine did not stop within %s and was killed (pid %d)\n", stopTimeout, pid)
	return nil
}

// printStatus reports whether the engine runs and how it is configured.
func printStatus() error {
	st, err := queryStatus(engineAddress())
	if err != nil {
		if pid, ok := recordedPid(); ok && alive(pid) {
			fmt.Printf("engine process %d exists but does not answer; see: nexalware agentos engine logs\n", pid)
			return nil
		}
		fmt.Println("engine is not running; start it with: nexalware agentos engine start")
		return nil
	}
	uptime := time.Since(time.Unix(st.GetStartedAtUnix(), 0)).Round(time.Second)
	fmt.Printf("engine running\n  version   %s\n  pid       %d\n  address   %s\n  uptime    %s\n  logs      %s\n",
		st.GetEngineVersion(), st.GetPid(), st.GetListen(), uptime, logFile)
	printProviders(st)
	printModules(st)
	printDrivers(st)
	return nil
}

// printDrivers lists each driver's state, version and restarts.
func printDrivers(st *agentosv1.StatusResponse) {
	for i, d := range st.GetDrivers() {
		label := "  drivers  "
		if i > 0 {
			label = "           "
		}
		line := d.GetName() + " (" + d.GetKind() + "): " + d.GetState()
		if d.GetVersion() != "" {
			line += ", version " + d.GetVersion()
		}
		if d.GetRestarts() > 0 {
			line += fmt.Sprintf(", restarted %d times", d.GetRestarts())
		}
		if d.GetReason() != "" {
			line += " (" + d.GetReason() + ")"
		}
		fmt.Println(label + " " + line)
	}
}

// printModules lists each module's health, with the reason when it is not ready.
func printModules(st *agentosv1.StatusResponse) {
	for i, m := range st.GetModules() {
		label := "  modules  "
		if i > 0 {
			label = "           "
		}
		line := m.GetName() + ": " + m.GetState()
		if m.GetReason() != "" {
			line += " (" + m.GetReason() + ")"
		}
		fmt.Println(label + " " + line)
	}
}

// printProviders lists configured providers and hints when there are none.
func printProviders(st *agentosv1.StatusResponse) {
	if len(st.GetProviders()) == 0 {
		fmt.Println("  providers none yet: fill in at least one key in .env; it is picked up automatically")
		return
	}
	fmt.Printf("  providers %s\n", strings.Join(st.GetProviders(), ", "))
}

// printLogs prints the last lines of the engine log, optionally following it.
func printLogs(lines int, follow bool) error {
	f, err := os.Open(logFile)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("no engine logs yet")
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	content, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	all := strings.Split(strings.TrimRight(string(content), "\n"), "\n")
	fmt.Println(strings.Join(all[max(0, len(all)-lines):], "\n"))
	for follow {
		time.Sleep(500 * time.Millisecond)
		if _, err := io.Copy(os.Stdout, f); err != nil {
			return err
		}
	}
	return nil
}

// queryStatus asks the engine at an address for its status.
func queryStatus(address string) (*agentosv1.StatusResponse, error) {
	client, ctx, closeConn, err := connect(address)
	if err != nil {
		return nil, err
	}
	defer closeConn()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return client.Status(ctx, &agentosv1.StatusRequest{})
}

// engineProcess builds the engine command with the terminal's variables only.
func engineProcess(bin, listen string) *exec.Cmd {
	cmd := exec.Command(bin, "-listen", listen, "-env-file", ".env")
	cmd.Env = terminalEnv
	return cmd
}

// enginePath finds nexalware-engine: NEXALWARE_ENGINE_BIN, next to this program, or on PATH.
func enginePath() (string, error) {
	if bin := os.Getenv("NEXALWARE_ENGINE_BIN"); bin != "" {
		return bin, nil
	}
	name := "nexalware-engine"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if self, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", errors.New("nexalware-engine was not found next to nexalware or on PATH; reinstall the SDK or set NEXALWARE_ENGINE_BIN")
}

// recordedPid reads the pid written by nexalware agentos engine start.
func recordedPid() (int, bool) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid, err == nil && pid > 0
}

// lastLogLine returns the engine's last log line, for startup errors.
func lastLogLine() string {
	content, err := os.ReadFile(logFile)
	if err != nil {
		return "no log"
	}
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	return lines[len(lines)-1]
}
