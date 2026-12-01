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

// OC-65a (DEVDESK-883): the bilan of a cluster deletion is `Deleted cluster 'dev'`, the text of the story
// (criterion 4), not the grammar of the others (`Deleted 'dev'`): ItemCluster names the type.
func TestSuccessLineOfACluster(t *testing.T) {
	for _, c := range []struct{ past, name, want string }{
		{"Deleted cluster", "dev", "Deleted cluster 'dev'"},
		{"Deleted cluster", "de\x07v", "Deleted cluster 'de?v'"},
		// Nothing printable is left: the sentence names the type, never an empty pair of quotes.
		{"Deleted", "", "Deleted the cluster"},
		{"Deleted", "\x1b[31m", "Deleted the cluster"},
	} {
		if got := SuccessLine(c.past, ItemCluster, c.name); got != c.want {
			t.Errorf("SuccessLine(%q, %q) = %q, want %q", c.past, c.name, got, c.want)
		}
	}
	if got := ItemCluster.noun(1); got != "cluster" {
		t.Errorf("ItemCluster.noun(1) = %q, want cluster", got)
	}
	if got := ItemCluster.noun(2); got != "clusters" {
		t.Errorf("ItemCluster.noun(2) = %q, want clusters", got)
	}
	var f FooterMessage
	if cmd := f.Succeeded("Deleted cluster", ItemCluster, "dev"); cmd == nil || f.Text() != "Deleted cluster 'dev'" || f.Level() != LevelInfo {
		t.Errorf("Succeeded = %q at %v (timer %v), want the line at Info with its timer", f.Text(), f.Level(), cmd != nil)
	}
}
