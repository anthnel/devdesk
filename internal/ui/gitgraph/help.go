package gitgraph

import (
	"strings"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// HelpBindings are the key bindings of a level's help, read from the key table (Rule 114): a
// line for every key the level binds, with its action and what it does, then a line for every
// cell where the key is greyed, with the reason it says when pressed. A help built from them
// cites only keys the level binds or greys. The key of ws that opens the view is not here: it
// belongs to the help of ws.
func HelpBindings(l keymap.GitLevel) []help.KeyBinding {
	var out []help.KeyBinding
	for _, b := range keymap.GitBindings() {
		if b.Scope != keymap.GitScopeView || !levelListed(b.LevelList(), l) {
			continue
		}
		out = append(out, help.KeyBinding{Key: b.Key, Description: string(b.Action) + ": " + b.Meaning})
	}
	for _, g := range keymap.GitGreys() {
		if g.Level != l {
			continue
		}
		out = append(out, help.KeyBinding{Key: g.Key, Description: "Greyed on " + string(g.On) + ": " + g.Reason})
	}
	return out
}

func levelListed(ls []keymap.GitLevel, l keymap.GitLevel) bool {
	for _, x := range ls {
		if x == l {
			return true
		}
	}
	return false
}

// RefusalsHelpSection explains, in the help of the view, why a key can be greyed or refused:
// it lists the reasons that do not depend on a name. It cites no key.
func RefusalsHelpSection() help.Section {
	var b strings.Builder
	b.WriteString("A greyed key stays in the header and says why when it is pressed. The reasons that apply to the whole view:")
	for _, e := range registry {
		if e.Scope == ScopeCell || !e.Fixed() || e.Level != components.LevelWarning {
			continue
		}
		b.WriteString("\n- " + e.Format)
	}
	return help.Section{Title: "When a key is greyed", Body: b.String()}
}
