package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// linuxModifiers are the names xdotool and wtype give the modifier keys.
var linuxModifiers = map[string]string{"cmd": "super", "command": "super", "ctrl": "ctrl", "control": "ctrl", "alt": "alt",
	"option": "alt", "shift": "shift", "win": "super", "super": "super"}

// inputCodes are Linux's key codes, which ydotool presses.
var inputCodes = func() map[string]int {
	codes := map[string]int{"esc": 1, "escape": 1, "-": 12, "=": 13, "backspace": 14, "tab": 15, "[": 26, "]": 27, "enter": 28,
		"return": 28, "ctrl": 29, ";": 39, "'": 40, "`": 41, "shift": 42, "\\": 43, ",": 51, ".": 52, "/": 53, "alt": 56,
		"space": 57, "f11": 87, "f12": 88, "home": 102, "up": 103, "pageup": 104, "left": 105, "right": 106, "end": 107,
		"down": 108, "pagedown": 109, "delete": 111, "super": 125}
	for i, c := range "1234567890" {
		codes[string(c)] = 2 + i
	}
	for _, row := range []struct {
		keys  string
		first int
	}{{"qwertyuiop", 16}, {"asdfghjkl", 30}, {"zxcvbnm", 44}} {
		for i, c := range row.keys {
			codes[string(c)] = row.first + i
		}
	}
	for i := range 10 {
		codes["f"+strconv.Itoa(i+1)] = 59 + i
	}
	return codes
}()

// ydotoolSocket is where ydotool's helper listens, when it runs.
func ydotoolSocket() string {
	for _, p := range []string{os.Getenv("YDOTOOL_SOCKET"), filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), ".ydotool_socket"), "/tmp/.ydotool_socket"} {
		if p == "" || p == ".ydotool_socket" {
			continue
		}
		if info, err := os.Stat(p); err == nil && info.Mode()&os.ModeSocket != 0 {
			return p
		}
	}
	return ""
}

// ydotoolOld reports whether ydotool is the old 0.1 kind (Ubuntu 24.04 ships it), which works
// without its helper but names keys and moves the mouse its own way.
var ydotoolOld = sync.OnceValue(func() bool {
	out, _ := exec.Command("ydotool").CombinedOutput()
	return strings.Contains(string(out), "recorder")
})

// uinputWritable reports whether this user may make input devices, which the old ydotool needs.
func uinputWritable() bool {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// ydotoolReady checks that ydotool can be used, saying what to do when not.
func ydotoolReady() error {
	if _, err := exec.LookPath("ydotool"); err != nil {
		return needsProgram("ydotool")
	}
	if ydotoolOld() && (uinputWritable() || ydotoolSocket() != "") {
		return nil
	}
	if ydotoolOld() {
		return errors.New("ydotool may not use the keyboard and mouse yet. Use install_program with \"ydotool\" to allow it; the " +
			"person is asked for their password in a window. Or give them these steps: " + uinputSteps)
	}
	if ydotoolSocket() == "" {
		return errors.New("ydotool's helper (ydotoold) is not running. Use install_program with \"ydotool\" to start it; the person " +
			"is asked for their password in a window. Or give them these steps: " + ydotoolSteps)
	}
	return nil
}

// ydotoolSteps tell the person how to start ydotool's helper themselves.
const ydotoolSteps = "1. Open a terminal. 2. Type: sudo -b ydotoold --socket-path=/tmp/.ydotool_socket --socket-own=$(id -u):$(id -g) " +
	"and press Enter. 3. Type your password when asked (nothing shows while you type) and press Enter. 4. Tell me when it is done."

// uinputSteps tell the person how to let the old ydotool use the keyboard and mouse themselves.
const uinputSteps = "1. Open a terminal. 2. Type: sudo setfacl -m u:$USER:rw /dev/uinput and press Enter. 3. Type your password " +
	"when asked (nothing shows while you type) and press Enter. 4. Tell me when it is done. (It lasts until the computer restarts.)"

// ydotool runs ydotool, with its helper's socket when it has one.
func (d *desktop) ydotool(ctx context.Context, args ...string) error {
	if err := ydotoolReady(); err != nil {
		return err
	}
	var env []string
	if socket := ydotoolSocket(); socket != "" {
		env = []string{"YDOTOOL_SOCKET=" + socket}
	}
	if ydotoolOld() {
		args = append([]string{args[0], "--delay", "0"}, args[1:]...)
	}
	return d.controlWith(ctx, env, append([]string{"ydotool"}, args...)...)
}

// ydotoolType types text with ydotool from a file, so text starting with "-" is never read as an option.
func (d *desktop) ydotoolType(ctx context.Context, text string) error {
	file, err := os.CreateTemp("", "nexalware-type-")
	if err != nil {
		return errors.New("there is no room for the text in the temporary folder")
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(text)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errors.New("the text could not be prepared")
	}
	return d.ydotool(ctx, "type", "--file", file.Name())
}

// oldKeyNames are the old ydotool's names for keys whose names here are symbols.
var oldKeyNames = map[string]string{"-": "minus", "=": "equal", "[": "leftbrace", "]": "rightbrace", ";": "semicolon",
	"'": "apostrophe", "`": "grave", "\\": "backslash", ",": "comma", ".": "dot", "/": "slash", "return": "enter"}

// linuxClick clicks at a fraction of the screen: with xdotool on X11, ydotool on Wayland.
func (d *desktop) linuxClick(ctx context.Context, fx, fy float64, button string, clicks int) error {
	if !wayland() {
		w, h, err := xGeometry(ctx)
		if err != nil {
			return err
		}
		return d.control(ctx, "xdotool", "mousemove", "--sync", strconv.Itoa(int(fx*float64(w))), strconv.Itoa(int(fy*float64(h))),
			"click", "--repeat", strconv.Itoa(clicks), map[string]string{"left": "1", "right": "3"}[button])
	}
	last := d.s.shotSize()
	w, h := last.screenWidth, last.screenHeight
	if w == 0 {
		w, h = last.width, last.height
	}
	x, y := strconv.Itoa(int(fx*float64(w))), strconv.Itoa(int(fy*float64(h)))
	if err := ydotoolReady(); err != nil {
		return err
	}
	if ydotoolOld() {
		if err := d.ydotool(ctx, "mousemove", x, y); err != nil {
			return err
		}
		for range clicks {
			if err := d.ydotool(ctx, "click", map[string]string{"left": "1", "right": "2"}[button]); err != nil {
				return err
			}
		}
		return nil
	}
	if err := d.ydotool(ctx, "mousemove", "--absolute", "-x", x, "-y", y); err != nil {
		return err
	}
	return d.ydotool(ctx, "click", "--repeat", strconv.Itoa(clicks), map[string]string{"left": "0xC0", "right": "0xC1"}[button])
}

// linuxType types text: with xdotool on X11; on Wayland with wtype, or ydotool where wtype cannot.
func (d *desktop) linuxType(ctx context.Context, text string) error {
	if !wayland() {
		return d.control(ctx, "xdotool", "type", "--delay", "8", "--", text)
	}
	if _, err := exec.LookPath("wtype"); err == nil {
		if err := d.control(ctx, "wtype", "--", text); err == nil {
			return nil
		}
	}
	return d.ydotoolType(ctx, text)
}

// linuxKeys presses a key with modifiers: with xdotool on X11; on Wayland with wtype, or ydotool.
func (d *desktop) linuxKeys(ctx context.Context, mods []string, key string) error {
	names := make([]string, 0, len(mods))
	for _, m := range mods {
		names = append(names, linuxModifiers[m])
	}
	symbol := key
	if x, ok := xKeys[key]; ok {
		symbol = x
	} else if strings.HasPrefix(key, "f") && len(key) > 1 {
		symbol = strings.ToUpper(key)
	}
	if !wayland() {
		return d.control(ctx, "xdotool", "key", "--", strings.Join(append(names, symbol), "+"))
	}
	if _, err := exec.LookPath("wtype"); err == nil {
		wtypeName := func(m string) string { return strings.Replace(m, "super", "logo", 1) }
		var args []string
		for _, m := range names {
			args = append(args, "-M", wtypeName(m))
		}
		args = append(args, "-k", symbol)
		for i := len(names) - 1; i >= 0; i-- {
			args = append(args, "-m", wtypeName(names[i]))
		}
		if err := d.control(ctx, append([]string{"wtype"}, args...)...); err == nil {
			return nil
		}
	}
	if err := ydotoolReady(); err != nil {
		return err
	}
	if ydotoolOld() {
		name := key
		if n, ok := oldKeyNames[key]; ok {
			name = n
		}
		return d.ydotool(ctx, "key", strings.Join(append(slices.Clone(names), name), "+"))
	}
	presses := make([]string, 0, 2*len(names)+2)
	for _, k := range append(slices.Clone(names), key) {
		code, ok := inputCodes[k]
		if !ok {
			return fmt.Errorf("%s cannot be pressed with ydotool", k)
		}
		presses = append(presses, strconv.Itoa(code)+":1")
	}
	for i := len(names); i >= 0; i-- {
		k := key
		if i < len(names) {
			k = names[i]
		}
		presses = append(presses, strconv.Itoa(inputCodes[k])+":0")
	}
	return d.ydotool(ctx, append([]string{"key"}, presses...)...)
}

// xGeometry is the X11 screen's size in pixels.
func xGeometry(ctx context.Context) (int, int, error) {
	if os.Getenv("DISPLAY") == "" {
		return 0, 0, errors.New("no X11 or Wayland desktop was found, so there is no screen to control")
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		return 0, 0, needsProgram("xdotool")
	}
	out, err := exec.CommandContext(ctx, "xdotool", "getdisplaygeometry").Output()
	if err != nil {
		return 0, 0, errors.New("the screen's size could not be read")
	}
	var w, h int
	if _, err := fmt.Sscan(string(out), &w, &h); err != nil || w == 0 {
		return 0, 0, errors.New("the screen's size could not be read")
	}
	return w, h, nil
}
