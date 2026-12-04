package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// shot is the size of the last screenshot the model saw, and of the screen it was taken of, so clicks
// can be placed on the screen.
type shot struct {
	width, height             int
	screenWidth, screenHeight int
}

// rememberShot keeps the size of the screenshot the model just saw and of the screen.
func (s *Session) rememberShot(width, height, screenWidth, screenHeight int) {
	s.mu.Lock()
	s.lastShot = shot{width, height, screenWidth, screenHeight}
	s.mu.Unlock()
}

// shotSize is the size of the last screenshot the model saw; zero when it saw none.
func (s *Session) shotSize() shot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastShot
}

var (
	keyCombo = regexp.MustCompile(`^(?i)((cmd|command|ctrl|control|alt|option|shift|win|super)\+)*([a-z0-9]|f[1-9]|f1[0-2]|enter|return|tab|space|escape|esc|backspace|delete|up|down|left|right|home|end|pageup|pagedown|[-=\[\];',./` + "`" + `])$`)
	macKeys  = map[string]int{"enter": 36, "return": 36, "tab": 48, "space": 49, "backspace": 51, "escape": 53, "esc": 53,
		"delete": 117, "left": 123, "right": 124, "down": 125, "up": 126, "home": 115, "end": 119, "pageup": 116, "pagedown": 121,
		"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111}
	sendKeys = map[string]string{"enter": "{ENTER}", "return": "{ENTER}", "tab": "{TAB}", "space": " ", "backspace": "{BACKSPACE}",
		"escape": "{ESC}", "esc": "{ESC}", "delete": "{DELETE}", "left": "{LEFT}", "right": "{RIGHT}", "down": "{DOWN}", "up": "{UP}",
		"home": "{HOME}", "end": "{END}", "pageup": "{PGUP}", "pagedown": "{PGDN}"}
	xKeys = map[string]string{"enter": "Return", "return": "Return", "tab": "Tab", "space": "space", "backspace": "BackSpace",
		"escape": "Escape", "esc": "Escape", "delete": "Delete", "left": "Left", "right": "Right", "down": "Down", "up": "Up",
		"home": "Home", "end": "End", "pageup": "Prior", "pagedown": "Next"}
)

// macClick clicks with CoreGraphics at a fraction of the main screen, after checking Accessibility.
const macClick = `ObjC.import('AppKit'); ObjC.import('CoreGraphics'); ObjC.import('ApplicationServices');
function run(argv) {
  if (!$.AXIsProcessTrusted()) {
    $.AXIsProcessTrustedWithOptions($({AXTrustedCheckOptionPrompt: true}));
    return 'not allowed assistive access';
  }
  var f = $.NSScreen.mainScreen.frame;
  var p = $.CGPointMake(parseFloat(argv[0]) * f.size.width, parseFloat(argv[1]) * f.size.height);
  var right = argv[2] === 'right';
  var button = right ? $.kCGMouseButtonRight : $.kCGMouseButtonLeft;
  var down = right ? $.kCGEventRightMouseDown : $.kCGEventLeftMouseDown;
  var up = right ? $.kCGEventRightMouseUp : $.kCGEventLeftMouseUp;
  $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventMouseMoved, p, button));
  for (var i = 1; i <= parseInt(argv[3]); i++) {
    var d = $.CGEventCreateMouseEvent(null, down, p, button);
    $.CGEventSetIntegerValueField(d, $.kCGMouseEventClickState, i);
    $.CGEventPost($.kCGHIDEventTap, d);
    var u = $.CGEventCreateMouseEvent(null, up, p, button);
    $.CGEventSetIntegerValueField(u, $.kCGMouseEventClickState, i);
    $.CGEventPost($.kCGHIDEventTap, u);
  }
  return 'ok';
}`

// macTrusted reports whether macOS lets the engine's app control the computer, asking once if not.
const macTrusted = `ObjC.import('ApplicationServices');
function run() {
  if ($.AXIsProcessTrusted()) return 'ok';
  $.AXIsProcessTrustedWithOptions($({AXTrustedCheckOptionPrompt: true}));
  return 'not allowed assistive access';
}`

// mouseTools make the agent's mouse and keyboard tools; each asks first.
func mouseTools(s *Session) []Tool {
	d := &desktop{s: s}
	note := " The person is asked first, every time. Take a screenshot after to see what happened."
	return []Tool{
		{Name: "click", Touches: "screen", AsksFirst: true, Changes: true, Timeout: desktopTimeout, Run: d.click,
			Description: "Clicks on the screen at a point of the last screenshot, in its pixels (0,0 is the top left)." + note,
			Parameters: `{"type":"object","properties":{"x":{"type":"integer","minimum":0},"y":{"type":"integer","minimum":0},` +
				`"button":{"type":"string","enum":["left","right"]},"clicks":{"type":"integer","minimum":1,"maximum":3,"description":"2 for a double click."}},` +
				`"required":["x","y"],"additionalProperties":false}`},
		{Name: "type_text", Touches: "screen", AsksFirst: true, Changes: true, Timeout: desktopTimeout, Run: d.typeText,
			Description: "Types text where the cursor is, as if on the keyboard. Never type passwords." + note,
			Parameters:  `{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":2000}},"required":["text"],"additionalProperties":false}`},
		{Name: "press_keys", Touches: "screen", AsksFirst: true, Changes: true, Timeout: desktopTimeout, Run: d.pressKeys,
			Description: "Presses a key or shortcut, e.g. enter, tab, escape, pagedown, cmd+c (macOS) or ctrl+c." + note,
			Parameters:  `{"type":"object","properties":{"keys":{"type":"string","minLength":1,"maxLength":40}},"required":["keys"],"additionalProperties":false}`},
	}
}

// buildMouse makes mouse_and_keyboard.
func buildMouse(settings json.RawMessage, _ Policy, s *Session) ([]Tool, error) {
	var none struct{}
	if err := decode(settings, &none); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("it needs a run on this computer")
	}
	return mouseTools(s), nil
}

// control runs one program that controls the mouse or keyboard and turns a refusal into a plain note.
func (d *desktop) control(ctx context.Context, args ...string) error {
	return d.controlWith(ctx, nil, args...)
}

// controlWith is control with more environment variables for the program.
func (d *desktop) controlWith(ctx context.Context, env []string, args ...string) error {
	if err := d.screenReady(ctx, false); err != nil {
		return err
	}
	asked := []osQuestion{{key: "accessibility", asking: "let " + hostApp() + " control this computer (Accessibility)",
		settings: "System Settings → Privacy & Security → Accessibility, then turn on " + hostApp(), refused: accessibleNo, pane: "Privacy_Accessibility"}}
	if runtime.GOOS == "darwin" {
		if q := d.s.refusedBefore(asked); q != nil {
			return fmt.Errorf("not done: %s", refusedNote(*q))
		}
	}
	if _, err := exec.LookPath(args[0]); err != nil {
		if _, known := helpers[args[0]]; known {
			return needsProgram(args[0])
		}
		return fmt.Errorf("%s was not found", args[0])
	}
	ctx, cancel := context.WithTimeout(ctx, desktopTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	if runtime.GOOS == "darwin" {
		if note := d.s.osRefused(ctx, asked, string(out)); note != "" {
			return errors.New(note)
		}
	}
	if err != nil {
		return fmt.Errorf("it did not work: %s", clip(strings.TrimSpace(string(out)+" "+err.Error()), 300))
	}
	return nil
}

// click clicks at a point of the last screenshot.
func (d *desktop) click(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		X, Y   int
		Button string
		Clicks int
	}
	_ = json.Unmarshal(arguments, &in)
	last := d.s.shotSize()
	if last.width == 0 {
		return "", errors.New("take a screenshot first, so you can see where to click")
	}
	if in.X >= last.width || in.Y >= last.height {
		return "", fmt.Errorf("the point is outside the screenshot, which is %dx%d", last.width, last.height)
	}
	if in.Button == "" {
		in.Button = "left"
	}
	in.Clicks = max(in.Clicks, 1)
	fx, fy := (float64(in.X)+0.5)/float64(last.width), (float64(in.Y)+0.5)/float64(last.height)
	var err error
	switch runtime.GOOS {
	case "darwin":
		err = d.control(ctx, "osascript", "-l", "JavaScript", "-e", macClick, ftoa(fx), ftoa(fy), in.Button, strconv.Itoa(in.Clicks))
	case "windows":
		flags := map[string]string{"left": "0x0002,0x0004", "right": "0x0008,0x0010"}[in.Button]
		script := `Add-Type -AssemblyName System.Windows.Forms; Add-Type -Name U -Namespace W -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y); [DllImport("user32.dll")] public static extern void mouse_event(int f,int x,int y,int d,int e);'; ` +
			`$b=[System.Windows.Forms.Screen]::PrimaryScreen.Bounds; [W.U]::SetCursorPos([int]($b.Width*[double]$args[0]),[int]($b.Height*[double]$args[1])); ` +
			`$f=$args[2].Split(','); for($i=0;$i -lt [int]$args[3];$i++){[W.U]::mouse_event([Convert]::ToInt32($f[0],16),0,0,0,0);[W.U]::mouse_event([Convert]::ToInt32($f[1],16),0,0,0,0)}`
		err = d.control(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script, ftoa(fx), ftoa(fy), flags, strconv.Itoa(in.Clicks))
	default:
		err = d.linuxClick(ctx, fx, fy, in.Button, in.Clicks)
	}
	if err != nil {
		return "", err
	}
	return result(map[string]any{"clicked": true, "x": in.X, "y": in.Y})
}

// typeText types text where the cursor is.
func (d *desktop) typeText(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(arguments, &in)
	var err error
	switch runtime.GOOS {
	case "darwin":
		if err = d.trusted(ctx); err == nil {
			err = d.control(ctx, "osascript", "-e", "on run argv", "-e", `tell application "System Events" to keystroke (item 1 of argv)`, "-e", "end run", in.Text)
		}
	case "windows":
		escaped := regexp.MustCompile(`[+^%~(){}\[\]]`).ReplaceAllString(in.Text, "{$0}")
		err = d.control(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.SendKeys]::SendWait($args[0])", escaped)
	default:
		err = d.linuxType(ctx, in.Text)
	}
	if err != nil {
		return "", err
	}
	return result(map[string]any{"typed": len([]rune(in.Text))})
}

// pressKeys presses one key or shortcut.
func (d *desktop) pressKeys(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Keys string `json:"keys"`
	}
	_ = json.Unmarshal(arguments, &in)
	combo := strings.ToLower(strings.ReplaceAll(in.Keys, " ", ""))
	if !keyCombo.MatchString(combo) {
		return "", errors.New("name keys like enter, tab, escape, pagedown, f5, cmd+c or ctrl+shift+t")
	}
	parts := strings.Split(combo, "+")
	key, mods := parts[len(parts)-1], parts[:len(parts)-1]
	var err error
	switch runtime.GOOS {
	case "darwin":
		var using []string
		for _, m := range mods {
			using = append(using, map[string]string{"cmd": "command down", "command": "command down", "ctrl": "control down", "control": "control down",
				"alt": "option down", "option": "option down", "shift": "shift down", "win": "command down", "super": "command down"}[m])
		}
		line := fmt.Sprintf("keystroke %q", key)
		if code, ok := macKeys[key]; ok {
			line = fmt.Sprintf("key code %d", code)
		}
		if len(using) > 0 {
			line += " using {" + strings.Join(using, ", ") + "}"
		}
		if err = d.trusted(ctx); err == nil {
			err = d.control(ctx, "osascript", "-e", `tell application "System Events" to `+line)
		}
	case "windows":
		var prefix string
		for _, m := range mods {
			prefix += map[string]string{"ctrl": "^", "control": "^", "alt": "%", "option": "%", "shift": "+"}[m]
		}
		k, ok := sendKeys[key]
		if !ok {
			k = key
			if strings.HasPrefix(key, "f") && len(key) > 1 {
				k = "{" + strings.ToUpper(key) + "}"
			} else if strings.ContainsAny(key, "+^%~()[]") {
				k = "{" + key + "}"
			}
		}
		err = d.control(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.SendKeys]::SendWait($args[0])", prefix+k)
	default:
		err = d.linuxKeys(ctx, mods, key)
	}
	if err != nil {
		return "", err
	}
	return result(map[string]any{"pressed": in.Keys})
}

// trusted checks on macOS that the engine's app may control the computer, showing macOS's question once.
func (d *desktop) trusted(ctx context.Context) error {
	return d.control(ctx, "osascript", "-l", "JavaScript", "-e", macTrusted)
}

// ftoa writes a fraction for a script.
func ftoa(f float64) string {
	return strconv.FormatFloat(f, 'f', 5, 64)
}
