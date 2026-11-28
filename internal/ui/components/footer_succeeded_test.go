package components

import (
	"testing"
)

// OC-34: the line an action that worked ends with.

func TestSuccessLineNamesTheTargetThroughPrintable(t *testing.T) {
	cases := []struct {
		name string
		kind ItemKind
		want string
	}{
		{"web", ItemContainer, "Stopped 'web'"},
		{"we\nb\x1b[31m", ItemContainer, "Stopped 'we?b'"},
		{"", ItemImage, "Stopped the image"},
		{"\x1b[31m", ItemNetwork, "Stopped the network"},
		{"", ItemVolume, "Stopped the volume"},
	}
	for _, c := range cases {
		if got := SuccessLine("Stopped", c.kind, c.name); got != c.want {
			t.Errorf("SuccessLine(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSucceededYieldsToAWarningAndAnErrorButNotToAnInfo(t *testing.T) {
	var f FooterMessage
	f.Info("older")
	if cmd := f.Succeeded("Deleted", ItemVolume, "v"); cmd == nil || f.Text() != "Deleted 'v'" || f.Level() != LevelInfo {
		t.Fatalf("an Info on screen must give way: cmd=%v text=%q", cmd != nil, f.Text())
	}
	for name, set := range map[string]func(string){
		"warning": func(s string) { f.Warn(s) },
		"error":   func(s string) { f.Error(s) },
	} {
		set("held")
		id := f.ID()
		if cmd := f.Succeeded("Deleted", ItemVolume, "v"); cmd != nil || f.Text() != "held" || f.ID() != id {
			t.Errorf("%s: the success replaced it (cmd=%v text=%q)", name, cmd != nil, f.Text())
		}
	}
}

func TestSucceededSurvivesAListRefreshAndIsReplacedByTheNextMessage(t *testing.T) {
	var f FooterMessage
	f.Succeeded("Killed", ItemContainer, "web")
	f.ClearUnlessRemoval()
	if f.Text() != "Killed 'web'" {
		t.Fatalf("the list refresh wiped the success line: %q", f.Text())
	}
	f.Info("later")
	f.ClearUnlessRemoval()
	if f.IsSet() {
		t.Errorf("a plain Info kept the protection of the success: %q", f.Text())
	}
}
