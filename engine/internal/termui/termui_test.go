package termui

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlainScreensTakeDefaultsAndHaveNoColour(t *testing.T) {
	var out bytes.Buffer
	ui := NewPlain(&out)
	ui.Banner("0.2.0")
	ui.Intro("Checking")
	ui.Done("Ready", "note")
	ui.Warn("Careful")
	s := ui.Spin("Working…")
	s.Fail("Did not work")
	i, err := ui.Select("Level?", nil, []Option{{Label: "Best"}, {Label: "Everyday"}}, 1)
	if err != nil || i != 1 {
		t.Fatalf("Select = %d, %v", i, err)
	}
	picked, _ := ui.MultiSelect("Which?", nil, []Option{{Label: "a"}, {Label: "b"}}, []int{1})
	if len(picked) != 1 || picked[0] != 1 {
		t.Fatalf("MultiSelect = %v", picked)
	}
	yes, _ := ui.Confirm("Save?", nil, "Yes", "No", true)
	if !yes {
		t.Fatal("Confirm did not take its default")
	}
	ui.Outro("Saved.")
	text := out.String()
	if strings.Contains(text, "\x1b[") {
		t.Errorf("plain output has colour codes: %q", text)
	}
	for _, want := range []string{"NEXALWARE AGENTOS", "v0.2.0", "✓  Ready  note", "!  Careful", "x  Did not work", "?  Level?", "Everyday", "b", "Saved."} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestTheBannerFadesBetweenTheBrandColours(t *testing.T) {
	var out bytes.Buffer
	ui := &UI{out: &out, color: true, width: 100}
	ui.Banner("")
	text := out.String()
	if !strings.Contains(text, "\x1b[38;2;125;195;240m") || !strings.Contains(text, "A  G  E  N  T  O  S") {
		t.Errorf("banner = %q", text[:200])
	}
	out.Reset()
	(&UI{out: &out, color: true, width: 60}).Banner("")
	if strings.Contains(out.String(), "███") {
		t.Error("a narrow window got the large banner")
	}
}
