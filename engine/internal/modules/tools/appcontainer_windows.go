//go:build windows

package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// containerCheckTime is the longest the check that the AppContainer works may take.
const containerCheckTime = 30 * time.Second

// containedEnv marks the engine started again to run one command inside the AppContainer; its value
// is "net" when the command may use the internet.
const containedEnv = "NEXALWARE_APPCONTAINER"

// containerName is the AppContainer every sandboxed command runs in.
const containerName = "nexalware.agentos.commands"

const (
	procThreadAttributeSecurityCapabilities = 0x00020009
	readAndRun                              = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE
	passThrough                             = windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	allAccess                               = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF
	changeAccess                            = windows.FILE_GENERIC_WRITE | windows.DELETE | 0x40
)

var (
	userenv          = windows.NewLazySystemDLL("userenv.dll")
	createProfile    = userenv.NewProc("CreateAppContainerProfile")
	deriveSid        = userenv.NewProc("DeriveAppContainerSidFromAppContainerName")
	containerFolder  = userenv.NewProc("GetAppContainerFolderPath")
	networkCaps      = []string{"S-1-15-3-1", "S-1-15-3-3"}
	grantedMu        sync.Mutex
	grantedThisStart = map[string]bool{}
)

// securityCapabilities is Windows' SECURITY_CAPABILITIES: the AppContainer and what it may do.
type securityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

// containerSID is the AppContainer's identity, made once per computer.
var containerSID = sync.OnceValues(func() (*windows.SID, error) {
	name, _ := windows.UTF16PtrFromString(containerName)
	display, _ := windows.UTF16PtrFromString("Nexalware AgentOS commands")
	var sid *windows.SID
	hr, _, _ := createProfile.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(display)), uintptr(unsafe.Pointer(display)),
		0, 0, uintptr(unsafe.Pointer(&sid)))
	if hr != 0 {
		hr, _, _ = deriveSid.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&sid)))
		if hr != 0 {
			return nil, fmt.Errorf("the AppContainer could not be made (0x%x)", hr)
		}
	}
	defer windows.FreeSid(sid)
	return sid.Copy()
})

func init() {
	if mode, ok := os.LookupEnv(containedEnv); ok {
		os.Exit(runContained(mode == "net", os.Args[1:]))
	}
}

// runContained runs a command inside the AppContainer with this process's input and output, waits
// for it, and returns its exit code; the command dies with this process.
func runContained(network bool, args []string) int {
	if len(args) == 0 {
		return 2
	}
	longFolder()
	sid, err := containerSID()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		return 125
	}
	caps := make([]windows.SIDAndAttributes, 0, len(networkCaps))
	if network {
		for _, c := range networkCaps {
			capSid, err := windows.StringToSid(c)
			if err == nil {
				caps = append(caps, windows.SIDAndAttributes{Sid: capSid, Attributes: windows.SE_GROUP_ENABLED})
			}
		}
	}
	sc := securityCapabilities{AppContainerSid: sid, CapabilityCount: uint32(len(caps))}
	if len(caps) > 0 {
		sc.Capabilities = &caps[0]
	}
	var handles []windows.Handle
	for _, std := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		h, err := windows.GetStdHandle(std)
		if err != nil || h == 0 || h == windows.InvalidHandle || slices.Contains(handles, h) {
			continue
		}
		if windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT) == nil {
			handles = append(handles, h)
		}
	}
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		return 125
	}
	defer attrs.Delete()
	if err := attrs.Update(procThreadAttributeSecurityCapabilities, unsafe.Pointer(&sc), unsafe.Sizeof(sc)); err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		return 125
	}
	if len(handles) > 0 {
		if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]),
			uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
			fmt.Fprintln(os.Stderr, "sandbox:", err)
			return 125
		}
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, _ = windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	si.StdOutput, _ = windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	si.StdErr, _ = windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	env := containedEnvironment(sid)
	block, err := environmentBlock(env)
	if err != nil {
		return 125
	}
	line, _ := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	dir, _ := os.Getwd()
	cwd, _ := windows.UTF16PtrFromString(dir)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 125
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits))); err != nil {
		return 125
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(nil, line, nil, nil, true, flags, block, cwd, &si.StartupInfo, &pi); err != nil {
		fmt.Fprintln(os.Stderr, "sandbox: the command could not start:", err)
		return 126
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 125)
		return 125
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 125)
		return 125
	}
	if _, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE); err != nil {
		return 125
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		return 125
	}
	return int(code)
}

// longFolder moves into the long form of the working folder, e.g. C:\Users\runneradmin for
// C:\Users\RUNNER~1: finding a short name's long form needs reading the folders above it, which a
// command in the AppContainer may not, so it would be refused its own folder.
func longFolder() {
	if wd, err := os.Getwd(); err == nil {
		if long, err := filepath.EvalSymlinks(wd); err == nil && long != wd {
			_ = os.Chdir(long)
		}
	}
}

// containedEnvironment is this process's environment for the command, with temporary folders it
// may write to.
func containedEnvironment(sid *windows.SID) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(key, containedEnv) || strings.EqualFold(key, "TEMP") || strings.EqualFold(key, "TMP") {
			continue
		}
		env = append(env, kv)
	}
	if temp := containerTemp(sid); temp != "" {
		env = append(env, "TEMP="+temp, "TMP="+temp)
	}
	return env
}

// containerTemp is the AppContainer's own temporary folder.
func containerTemp(sid *windows.SID) string {
	text, _ := windows.UTF16PtrFromString(sid.String())
	var path *uint16
	if hr, _, _ := containerFolder.Call(uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(&path))); hr != 0 || path == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	temp := filepath.Join(windows.UTF16PtrToString(path), "Temp")
	_ = os.MkdirAll(temp, 0o700)
	return temp
}

// environmentBlock turns an environment into Windows' form: NUL-separated, sorted, ending in two NULs.
func environmentBlock(env []string) (*uint16, error) {
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	var block []uint16
	for _, kv := range env {
		if strings.ContainsRune(kv, 0) {
			continue
		}
		block = append(block, windows.StringToUTF16(kv)...)
	}
	block = append(block, 0)
	return &block[0], nil
}

// setAccess gives the AppContainer access to a file or folder, or denies it, unless it already has
// that rule; folders pass the rule to what is inside them.
func setAccess(path string, mask windows.ACCESS_MASK, mode windows.ACCESS_MODE) error {
	return setAccessOn(path, mask, mode, true)
}

// letPassThrough lets the AppContainer walk through every folder above path to reach it, as
// Windows checks each folder on the way: it may not list, open or change anything in them, and the
// permission is not passed down to what they hold. Only folders in the person's home folder, and the
// home folder itself, are changed: C:\ and C:\Users already let AppContainers through.
func letPassThrough(path string) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	if long, err := filepath.EvalSymlinks(home); err == nil {
		home = long
	}
	for dir := filepath.Dir(path); dir != path && inside(home, dir); path, dir = dir, filepath.Dir(dir) {
		_ = setAccessOn(dir, passThrough, windows.GRANT_ACCESS, false)
	}
}

// setAccessOn is setAccess, passing the permission down to what a folder holds only when inherit is set.
func setAccessOn(path string, mask windows.ACCESS_MASK, mode windows.ACCESS_MODE, inherit bool) error {
	key := fmt.Sprintf("%d:%d:%t:%s", mode, mask, inherit, strings.ToLower(path))
	grantedMu.Lock()
	defer grantedMu.Unlock()
	if grantedThisStart[key] {
		return nil
	}
	sid, err := containerSID()
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if hasRule(dacl, sid, mode, mask) {
		grantedThisStart[key] = true
		return nil
	}
	flags := uint32(windows.NO_INHERITANCE)
	if info.IsDir() && inherit {
		flags = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{AccessPermissions: mask, AccessMode: mode, Inheritance: flags,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN,
			TrusteeValue: windows.TrusteeValueFromSID(sid)}}}, dacl)
	if err != nil {
		return err
	}
	if inherit {
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
			return err
		}
	} else if err := setOwnDACL(path, acl); err != nil {
		return err
	}
	grantedThisStart[key] = true
	return nil
}

// setOwnDACL sets the permissions of one file or folder alone. SetNamedSecurityInfo would also go
// through everything inside a folder to update what it passes down, which on a home folder takes
// minutes and touches every file in it.
func setOwnDACL(path string, acl *windows.ACL) error {
	sd, err := windows.NewSecurityDescriptor()
	if err != nil {
		return err
	}
	if err := sd.SetDACL(acl, true, false); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.WRITE_DAC|windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, sd)
}

// hasRule reports whether a DACL already gives or denies the AppContainer this access explicitly.
func hasRule(dacl *windows.ACL, sid *windows.SID, mode windows.ACCESS_MODE, mask windows.ACCESS_MASK) bool {
	if dacl == nil {
		return false
	}
	want := uint8(windows.ACCESS_ALLOWED_ACE_TYPE)
	if mode == windows.DENY_ACCESS {
		want = windows.ACCESS_DENIED_ACE_TYPE
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace.Header.AceType != want || ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
			continue
		}
		if (*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(sid) && ace.Mask&mask == mask {
			return true
		}
	}
	return false
}

// containedScript readies PowerShell in the AppContainer before the command: there it does not load
// its own commands by itself, since it may not read the person's AppData, and it starts in C:\ rather
// than in the command's folder.
func containedScript(folder, script string) string {
	return "Import-Module Microsoft.PowerShell.Management, Microsoft.PowerShell.Utility -ErrorAction SilentlyContinue; " +
		"Set-Location -LiteralPath '" + strings.ReplaceAll(folder, "'", "''") + "'; " + script
}

// containerArgs prepares the folders a command may use and returns how to start it in the
// AppContainer: the engine itself, started again with containedEnv.
func (t *terminal) containerArgs(args, writable []string, folder string, network bool) ([]string, []string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, nil, errors.New("the sandbox cannot find the engine's program")
	}
	for _, w := range writable {
		if _, err := os.Stat(w); err != nil {
			continue
		}
		if err := setAccess(w, allAccess, windows.GRANT_ACCESS); err != nil {
			return nil, nil, fmt.Errorf("the sandbox could not open %s to commands: %v", t.s.tilde(w), err)
		}
		letPassThrough(w)
		for _, guarded := range append([]string{filepath.Join(w, ".nexalware"), filepath.Join(w, ".env")}, keyFiles(w)...) {
			if _, err := os.Lstat(guarded); err == nil {
				if err := setAccess(guarded, allAccess, windows.DENY_ACCESS); err != nil {
					return nil, nil, fmt.Errorf("the sandbox could not close %s to commands: %v", t.s.tilde(guarded), err)
				}
			}
		}
		if toml := filepath.Join(w, "nexalware.toml"); fileExists(toml) {
			if err := setAccess(toml, changeAccess, windows.DENY_ACCESS); err != nil {
				return nil, nil, fmt.Errorf("the sandbox could not close %s to commands: %v", t.s.tilde(toml), err)
			}
		}
	}
	if t.s.engine != "" && fileExists(t.s.engine) {
		_ = setAccess(t.s.engine, allAccess, windows.DENY_ACCESS)
	}
	if !slices.ContainsFunc(writable, func(w string) bool { return inside(w, folder) }) {
		if err := setAccess(folder, readAndRun, windows.GRANT_ACCESS); err != nil {
			return nil, nil, fmt.Errorf("the sandbox could not let commands read %s: %v", t.s.tilde(folder), err)
		}
		letPassThrough(folder)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if t.s.home != "" && inside(t.s.home, dir) && fileExists(dir) {
			_ = setAccess(dir, readAndRun, windows.GRANT_ACCESS)
		}
	}
	mode := "local"
	if network {
		mode = "net"
	}
	if len(args) > 0 {
		args = append(slices.Clone(args[:len(args)-1]), containedScript(folder, args[len(args)-1]))
	}
	return append([]string{self}, args...), []string{containedEnv + "=" + mode}, nil
}

// engineJob holds the helpers the engine starts again, so they end when the engine does, even if it
// is stopped or crashes; 0 when Windows would not make it.
var engineJob = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
})

// endWithEngine ties a helper the engine started to the engine, so it ends when the engine does.
func endWithEngine(p *os.Process) {
	job := engineJob()
	if job == 0 || p == nil {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.AssignProcessToJobObject(job, h)
}

// longTemp makes a temporary folder and returns its long path.
func longTemp() (string, error) {
	dir, err := os.MkdirTemp("", "nexalware-sandbox-")
	if err != nil {
		return "", err
	}
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		return long, nil
	}
	return dir, nil
}

// containerWorks checks once that a command in the AppContainer runs, can write where it was let,
// and cannot write anywhere else.
func containerWorks() bool {
	return containerProblem() == nil
}

// containerProblem is why the AppContainer sandbox does not work here, checked once; nil when it works.
var containerProblem = sync.OnceValue(func() error {
	if _, err := containerSID(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("the engine's own program could not be found: %w", err)
	}
	allowed, err := longTemp()
	if err != nil {
		return err
	}
	defer os.RemoveAll(allowed)
	other, err := longTemp()
	if err != nil {
		return err
	}
	defer os.RemoveAll(other)
	if err := setAccess(allowed, allAccess, windows.GRANT_ACCESS); err != nil {
		return fmt.Errorf("the sandbox could not be let into a folder: %w", err)
	}
	letPassThrough(allowed)
	script := containedScript(allowed, "Set-Content -Path ok.txt -Value ok; Set-Content -Path '"+filepath.Join(other, "no.txt")+"' -Value no")
	ctx, cancel := context.WithTimeout(context.Background(), containerCheckTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, append(shellOf(), script)...)
	cmd.Dir = allowed
	cmd.Env = append(cleanEnvironment(), containedEnv+"=local")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("the sandbox check could not start: %w", err)
	}
	endWithEngine(cmd.Process)
	runErr := cmd.Wait()
	switch {
	case !fileExists(filepath.Join(allowed, "ok.txt")):
		return fmt.Errorf("a command in the sandbox could not write in its own folder (%v): %s", runErr, clip(out.String(), 2000))
	case fileExists(filepath.Join(other, "no.txt")):
		return errors.New("a command in the sandbox could write outside its folders")
	}
	return nil
})
