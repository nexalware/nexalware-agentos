// Package termui draws the nexalware command's screens: a branded banner, steps down a guide line,
// a spinner, and questions answered with the arrow keys. Without a terminal, or with NO_COLOR, it
// writes plain text and takes each question's default, so scripts and CI logs stay readable.
package termui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// ErrCancelled is returned when the user presses Ctrl-C or Esc at a question.
var ErrCancelled = errors.New("cancelled")

// rgb is a colour of the Nexalware palette.
type rgb struct{ r, g, b int }

// The Nexalware palette, from the website.
var (
	sky   = rgb{125, 195, 240}
	sage  = rgb{147, 201, 188}
	amber = rgb{242, 196, 109}
	red   = rgb{240, 125, 125}
	gray  = rgb{135, 140, 153}
	white = rgb{229, 231, 235}
)

// banner is "NEXALWARE" in large block letters; it needs 78 columns.
var banner = []string{
	" ███╗   ██╗███████╗██╗  ██╗ █████╗ ██╗     ██╗    ██╗ █████╗ ██████╗ ███████╗",
	" ████╗  ██║██╔════╝╚██╗██╔╝██╔══██╗██║     ██║    ██║██╔══██╗██╔══██╗██╔════╝",
	" ██╔██╗ ██║█████╗   ╚███╔╝ ███████║██║     ██║ █╗ ██║███████║██████╔╝█████╗",
	" ██║╚██╗██║██╔══╝   ██╔██╗ ██╔══██║██║     ██║███╗██║██╔══██║██╔══██╗██╔══╝",
	" ██║ ╚████║███████╗██╔╝ ██╗██║  ██║███████╗╚███╔███╔╝██║  ██║██║  ██║███████╗",
	" ╚═╝  ╚═══╝╚══════╝╚═╝  ╚═╝╚═╝  ╚═╝╚══════╝ ╚══╝╚══╝ ╚═╝  ╚═╝╚═╝  ╚═╝╚══════╝",
}

const bannerWidth = 78

// UI writes one command's screens.
//
// Fields:
//
//	color: Colours and symbols are on; false for pipes, CI and NO_COLOR.
//	interactive: Questions wait for the user; false when stdin is not a terminal or --yes was given.
//	width: The terminal's width in columns.
type UI struct {
	out         io.Writer
	in          *os.File
	color       bool
	interactive bool
	width       int
	mu          sync.Mutex
	gap         bool
}

// New prepares the screens on stdout; yes takes every question's default without asking.
func New(yes bool) *UI {
	outTTY := term.IsTerminal(int(os.Stdout.Fd()))
	width := 80
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		width = w
	}
	_, noColor := os.LookupEnv("NO_COLOR")
	return &UI{
		out:         os.Stdout,
		in:          os.Stdin,
		color:       outTTY && !noColor && os.Getenv("TERM") != "dumb",
		interactive: !yes && outTTY && term.IsTerminal(int(os.Stdin.Fd())),
		width:       width,
	}
}

// NewPlain writes plain text to out and answers every question with its default; for tests.
func NewPlain(out io.Writer) *UI {
	return &UI{out: out, width: 100}
}

// Interactive reports whether questions wait for the user.
func (u *UI) Interactive() bool {
	return u.interactive
}

// paint colours text when colours are on.
func (u *UI) paint(c rgb, text string) string {
	if !u.color || text == "" {
		return text
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", c.r, c.g, c.b, text)
}

// bold makes text bold when colours are on.
func (u *UI) bold(text string) string {
	if !u.color {
		return text
	}
	return "\x1b[1m" + text + "\x1b[22m"
}

// Dim greys text that is secondary, e.g. a hint.
func (u *UI) Dim(text string) string {
	return u.paint(gray, text)
}

// Accent colours text in the AgentOS blue, e.g. a command to run.
func (u *UI) Accent(text string) string {
	return u.paint(sky, text)
}

// symbol picks the guide symbol, or a plain one without colours.
func (u *UI) symbol(fancy, plain string) string {
	if u.color {
		return fancy
	}
	return plain
}

// println writes one line.
func (u *UI) println(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintln(u.out, text)
	u.gap = false
}

// Banner shows "NEXALWARE AGENTOS" in large letters, fading from AgentOS blue to Nexalware green,
// with a tagline; a narrow window gets a one-line title instead.
func (u *UI) Banner(version string) {
	tagline := "The open-source operating system for AI agents"
	if version != "" {
		tagline += " · v" + version
	}
	if !u.color || u.width < bannerWidth {
		u.println("")
		u.println(u.bold(u.paint(sky, "NEXALWARE AGENTOS")) + "  " + u.Dim(tagline))
		u.println("")
		return
	}
	u.println("")
	for _, line := range banner {
		var b strings.Builder
		i := 0
		for _, r := range line {
			c := blend(sky, sage, float64(i)/float64(bannerWidth))
			b.WriteString(fmt.Sprintf("\x1b[38;2;%d;%d;%dm%c", c.r, c.g, c.b, r))
			i++
		}
		b.WriteString("\x1b[0m")
		u.println(b.String())
	}
	u.println(center(u.bold(u.paint(white, "A  G  E  N  T  O  S")), len("A  G  E  N  T  O  S"), bannerWidth))
	u.println(center(u.Dim(tagline), utf8.RuneCountInString(tagline), bannerWidth))
	u.println("")
}

// blend mixes two colours; t from 0 (a) to 1 (b).
func blend(a, b rgb, t float64) rgb {
	mix := func(x, y int) int { return x + int(float64(y-x)*t) }
	return rgb{mix(a.r, b.r), mix(a.g, b.g), mix(a.b, b.b)}
}

// center pads text of a given visible length to the middle of width columns.
func center(text string, length, width int) string {
	if length >= width {
		return text
	}
	return strings.Repeat(" ", (width-length)/2) + text
}

// Intro opens a screen: "┌  title".
func (u *UI) Intro(title string) {
	u.println(u.Dim(u.symbol("┌", "")) + "  " + u.bold(title))
	u.Gap()
}

// Gap is an empty step of the guide line; two in a row show as one.
func (u *UI) Gap() {
	if u.gap {
		return
	}
	u.println(u.Dim(u.symbol("│", "")))
	u.gap = true
}

// Line writes text beside the guide line.
func (u *UI) Line(text string) {
	u.println(u.Dim(u.symbol("│", " ")) + "  " + text)
}

// Done marks a finished step: "◇  text  note".
func (u *UI) Done(text, note string) {
	line := u.paint(sage, u.symbol("◇", "✓")) + "  " + text
	if note != "" {
		line += "  " + u.Dim(note)
	}
	u.println(line)
}

// Warn marks something the user should know about: "▲  text".
func (u *UI) Warn(text string) {
	u.println(u.paint(amber, u.symbol("▲", "!")) + "  " + text)
}

// Fail marks a step that did not work: "■  text".
func (u *UI) Fail(text string) {
	u.println(u.paint(red, u.symbol("■", "x")) + "  " + text)
}

// Section starts a block of lines under a heading: "◆  title".
func (u *UI) Section(title string) {
	u.Gap()
	u.println(u.paint(sky, u.symbol("◆", "*")) + "  " + u.bold(title))
}

// Step writes a numbered step after the Outro, with more lines indented under it.
func (u *UI) Step(n int, text string, more ...string) {
	u.println(fmt.Sprintf("   %s  %s", u.Accent(fmt.Sprint(n)), text))
	for _, line := range more {
		u.println("      " + line)
	}
}

// Code writes a block of code indented under a step, in the AgentOS blue.
func (u *UI) Code(text string) {
	u.println("")
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			u.println("")
			continue
		}
		u.println("      " + u.Accent(line))
	}
	u.println("")
}

// Note writes a dim line after the Outro, e.g. where to find more.
func (u *UI) Note(text string) {
	u.println("   " + u.Dim(text))
}

// Outro closes a screen: "└  text".
func (u *UI) Outro(text string) {
	u.Gap()
	u.println(u.Dim(u.symbol("└", "")) + "  " + text)
	u.println("")
}

// Spinner is a step that is still working; finish it with Done or Fail.
type Spinner struct {
	ui      *UI
	stop    chan struct{}
	stopped chan struct{}
	once    sync.Once
}

// Spin shows a spinner beside text until the step is finished.
func (u *UI) Spin(text string) *Spinner {
	s := &Spinner{ui: u}
	if !u.color {
		return s
	}
	s.stop, s.stopped = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(s.stopped)
		frames := []string{"◒", "◐", "◓", "◑"}
		ticker := time.NewTicker(90 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; ; i++ {
			u.mu.Lock()
			fmt.Fprintf(u.out, "\r\x1b[K%s  %s", u.paint(sky, frames[i%len(frames)]), text)
			u.mu.Unlock()
			select {
			case <-s.stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return s
}

// clear stops the spinner and wipes its line.
func (s *Spinner) clear() {
	s.once.Do(func() {
		if s.stop == nil {
			return
		}
		close(s.stop)
		<-s.stopped
		s.ui.mu.Lock()
		fmt.Fprint(s.ui.out, "\r\x1b[K")
		s.ui.mu.Unlock()
	})
}

// Done finishes the step as done.
func (s *Spinner) Done(text, note string) {
	s.clear()
	s.ui.Done(text, note)
}

// Fail finishes the step as not done.
func (s *Spinner) Fail(text string) {
	s.clear()
	s.ui.Fail(text)
}

// Warn finishes the step as done with something the user should know about.
func (s *Spinner) Warn(text string) {
	s.clear()
	s.ui.Warn(text)
}

// Option is one answer to a question.
type Option struct {
	Label string
	Hint  string
}

// Select asks one question and returns the chosen option; help lines explain it in plain words.
func (u *UI) Select(question string, help []string, options []Option, def int) (int, error) {
	if !u.interactive {
		u.answered(question, options[def].Label)
		return def, nil
	}
	chosen := map[int]bool{}
	cursor, err := u.ask(question, help, options, def, false, chosen)
	if err != nil {
		return 0, err
	}
	u.answered(question, options[cursor].Label)
	return cursor, nil
}

// MultiSelect asks which options to pick, with preset ticked at first; space ticks one, Enter
// confirms. Without a terminal it picks the preset ones.
func (u *UI) MultiSelect(question string, help []string, options []Option, preset []int) ([]int, error) {
	chosen := map[int]bool{}
	for _, i := range preset {
		chosen[i] = true
	}
	if !u.interactive {
		var labels []string
		for _, i := range preset {
			labels = append(labels, options[i].Label)
		}
		if len(labels) == 0 {
			labels = []string{"none"}
		}
		u.answered(question, strings.Join(labels, ", "))
		return preset, nil
	}
	if _, err := u.ask(question, append(help, "Space to tick, Enter when done."), options, 0, true, chosen); err != nil {
		return nil, err
	}
	var picked []int
	var labels []string
	for i := range options {
		if chosen[i] {
			picked = append(picked, i)
			labels = append(labels, options[i].Label)
		}
	}
	if len(labels) == 0 {
		labels = []string{"none"}
	}
	u.answered(question, strings.Join(labels, ", "))
	return picked, nil
}

// Confirm asks a yes-or-no question; the default answer is first.
func (u *UI) Confirm(question string, help []string, yes, no string, def bool) (bool, error) {
	options := []Option{{Label: yes}, {Label: no}}
	start := 1
	if def {
		start = 0
	}
	i, err := u.Select(question, help, options, start)
	return i == 0, err
}

// answered leaves a finished question on screen: "◇  question" with the answer under it.
func (u *UI) answered(question, answer string) {
	u.println(u.paint(sage, u.symbol("◇", "?")) + "  " + question)
	u.Line(u.Dim(answer))
	u.Gap()
}

// ask draws a question in raw mode and reads keys until Enter; it returns the option under the cursor.
func (u *UI) ask(question string, help []string, options []Option, cursor int, multi bool, chosen map[int]bool) (int, error) {
	fd := int(u.in.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return cursor, nil
	}
	defer term.Restore(fd, state)
	fmt.Fprint(u.out, "\x1b[?25l")
	defer fmt.Fprint(u.out, "\x1b[?25h")
	widest := 0
	for _, o := range options {
		widest = max(widest, utf8.RuneCountInString(o.Label))
	}
	lines := 0
	draw := func() {
		if lines > 0 {
			fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", lines)
		}
		var b strings.Builder
		b.WriteString(u.paint(sky, "◆") + "  " + u.bold(question) + "\r\n")
		for _, h := range help {
			b.WriteString(u.Dim("│") + "  " + u.Dim(u.fit(h, 4)) + "\r\n")
		}
		for i, o := range options {
			mark := u.Dim("○")
			switch {
			case multi && chosen[i]:
				mark = u.paint(sage, "◼")
			case multi:
				mark = u.Dim("◻")
			case i == cursor:
				mark = u.paint(sky, "●")
			}
			label := o.Label
			if o.Hint != "" {
				label += strings.Repeat(" ", widest-utf8.RuneCountInString(o.Label))
			}
			if i == cursor {
				label = u.paint(white, label)
			} else {
				label = u.Dim(label)
			}
			hint := ""
			if o.Hint != "" {
				hint = "  " + u.Dim(o.Hint)
			}
			pointer := " "
			if multi && i == cursor {
				pointer = u.paint(sky, "›")
			}
			b.WriteString(u.Dim("│") + " " + pointer + mark + " " + label + hint + "\r\n")
		}
		b.WriteString(u.Dim("└") + "\r\n")
		fmt.Fprint(u.out, b.String())
		lines = 2 + len(help) + len(options)
	}
	draw()
	key := make([]byte, 8)
	for {
		n, err := u.in.Read(key)
		if err != nil {
			return cursor, ErrCancelled
		}
		switch k := string(key[:n]); {
		case k == "\x1b[A" || k == "k":
			cursor = (cursor - 1 + len(options)) % len(options)
		case k == "\x1b[B" || k == "j":
			cursor = (cursor + 1) % len(options)
		case k == " " && multi:
			chosen[cursor] = !chosen[cursor]
		case k == "\r" || k == "\n":
			fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", lines)
			return cursor, nil
		case k == "\x03" || k == "\x1b":
			fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", lines)
			return cursor, ErrCancelled
		}
		draw()
	}
}

// fit cuts text to the window, keeping room for the guide line.
func (u *UI) fit(text string, margin int) string {
	limit := u.width - margin
	if limit < 20 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit-1]) + "…"
}
