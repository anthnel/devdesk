package testutil

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// OC-32 (DEVDESK-830), Rule 114: a help text that names a key the view does not
// act on sends the user to try a shortcut that does nothing. The helpers below
// read the keys a help.Content cites and ask the view, by really sending each
// key, whether anything happens.
//
// What counts as "cited":
//
//   - the Key of a KeyBinding, with its qualifier: "N (Images)" is N, on the
//     Images tab; "↑/k" is ↑ and k; "tab / shift+tab" is both;
//   - in a description, only what cannot be mistaken for prose: a key between
//     quotes ('v', `T`), a ctrl chord (Ctrl+Y) and the word after "Press";
//   - in a section body, the same, and a bare key word on top: a single letter
//     other than the article "a" and the pronoun "I" ("f switches the display"),
//     an arrow, Enter, Esc, Space, Tab.
//
// What counts as "acted on", in a state of the view: the key is advertised by
// GetShortcuts (greyed or not: a greyed key says why when pressed), or sending
// it changes what the view renders or returns a Cmd.

// CitedKey is one key a help text names.
type CitedKey struct {
	// Key is the key as KeyPressMsg.String() spells it: "N", "enter", "ctrl+r",
	// "up", "space".
	Key string
	// Scopes are the qualifiers of a binding label: "N (Images)" has ["Images"].
	// Empty for an unqualified binding and for prose.
	Scopes []string
	// Section is the title of the section whose body cites the key; empty for a
	// binding.
	Section string
	// Source says where the key was read, for a failure message.
	Source string
}

// CitedLabel is a word in a binding's Key that is not a key ("Members
// (Registries)" names a column). A help text may keep one only on purpose, and
// the check says so.
type CitedLabel struct {
	Word   string
	Source string
}

var (
	// helpNamedKeys maps the spellings a help text uses to the name
	// KeyPressMsg.String() reports.
	helpNamedKeys = map[string]string{
		"enter": "enter", "esc": "esc", "tab": "tab", "shift+tab": "shift+tab", "space": "space",
		"up": "up", "down": "down", "left": "left", "right": "right",
		"pgup": "pgup", "pgdown": "pgdown", "home": "home", "end": "end",
		"↑": "up", "↓": "down", "←": "left", "→": "right",
		"shift+←": "shift+left", "shift+→": "shift+right",
	}
	// helpBareNamed are the named keys a section body may cite without quotes.
	// "tab" in lower case is left out: "the Images tab" is not a key. The arrows are
	// left out too: "node:20.11.1 → 20.11.4" is prose, and a binding that names an
	// arrow is read from its label.
	helpBareNamed = map[string]bool{
		"Enter": true, "enter": true, "Esc": true, "esc": true, "Space": true,
		"Tab": true, "Shift+Tab": true,
	}
	helpCtrl      = regexp.MustCompile(`^(?i)ctrl\+([a-z])$`)
	helpCtrlProse = regexp.MustCompile(`(?i)\bctrl\+([a-z])\b`)
	helpQuoted    = regexp.MustCompile("['`]([^'`\\s]{1,9})['`]")
	helpPress     = regexp.MustCompile(`(?i)\bpress\s+(\S+)`)
	helpScope     = regexp.MustCompile(`^(.*?)\s*\(([^)]*)\)$`)
)

// helpKeyName reports the key a token spells, if it spells one.
func helpKeyName(tok string) (string, bool) {
	if tok == "" {
		return "", false
	}
	if name, ok := helpNamedKeys[strings.ToLower(tok)]; ok {
		return name, true
	}
	if m := helpCtrl.FindStringSubmatch(tok); m != nil {
		return "ctrl+" + strings.ToLower(m[1]), true
	}
	if utf8.RuneCountInString(tok) == 1 {
		return tok, true
	}
	return "", false
}

// proseKey decides whether a token found in prose is a key. quoted tokens were
// written between quotes on purpose; bare ones must be unmistakable.
func proseKey(tok string, quoted bool) (string, bool) {
	name, ok := helpKeyName(tok)
	if !ok {
		return "", false
	}
	r, _ := utf8.DecodeRuneInString(tok)
	if utf8.RuneCountInString(tok) == 1 && !strings.ContainsRune("↑↓←→", r) {
		if tok == "/" {
			return name, true
		}
		if quoted && (tok == "." || tok == "?") {
			return name, true
		}
		if !unicode.IsLetter(r) || r > unicode.MaxASCII {
			return "", false
		}
		if tok == "a" || tok == "A" || tok == "I" {
			return "", quoted
		}
		return name, true
	}
	if helpCtrl.MatchString(tok) {
		return name, true
	}
	if quoted {
		return name, true
	}
	return name, helpBareNamed[tok]
}

func cleanProseToken(tok string) string {
	return strings.Trim(tok, ".,;:()\"'`*!?[]")
}

// proseKeys lists the keys a piece of prose cites, in order of appearance.
// bare turns on the unquoted words (section bodies only).
func proseKeys(text string, bare bool) []string {
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	type hit struct {
		pos  int
		name string
	}
	var hits []hit
	for _, m := range helpQuoted.FindAllStringSubmatchIndex(text, -1) {
		if name, ok := proseKey(text[m[2]:m[3]], true); ok {
			hits = append(hits, hit{m[0], name})
		}
	}
	for _, m := range helpCtrlProse.FindAllStringSubmatchIndex(text, -1) {
		hits = append(hits, hit{m[0], "ctrl+" + strings.ToLower(text[m[2]:m[3]])})
	}
	for _, m := range helpPress.FindAllStringSubmatchIndex(text, -1) {
		tok := cleanProseToken(text[m[2]:m[3]])
		if tok == "/" || tok == "" {
			tok = strings.TrimSpace(text[m[2]:m[3]])
		}
		if name, ok := proseKey(tok, false); ok {
			hits = append(hits, hit{m[0], name})
		}
	}
	if bare {
		pos := 0
		for _, field := range strings.Fields(text) {
			at := strings.Index(text[pos:], field) + pos
			pos = at + len(field)
			tok := cleanProseToken(field)
			if tok == "" && field == "/" {
				tok = "/"
			}
			if name, ok := proseKey(tok, false); ok {
				hits = append(hits, hit{at, name})
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.pos - b.pos })
	for _, h := range hits {
		add(h.name)
	}
	return out
}

// parseBindingKey splits "N (Images)" into its base and its scopes.
func parseBindingKey(raw string) (string, []string) {
	raw = strings.TrimSpace(raw)
	m := helpScope.FindStringSubmatch(raw)
	if m == nil {
		return raw, nil
	}
	var scopes []string
	for _, s := range strings.Split(m[2], ",") {
		if s = strings.TrimSpace(s); s != "" {
			scopes = append(scopes, s)
		}
	}
	return strings.TrimSpace(m[1]), scopes
}

// bindingTokens splits the base of a binding's Key into the words it lists.
func bindingTokens(base string) []string {
	if base == "/" {
		return []string{"/"}
	}
	var out []string
	for _, part := range strings.Split(base, " / ") {
		for _, tok := range strings.Split(part, "/") {
			if tok = strings.TrimSpace(tok); tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}

// CitedKeys reads every key a help.Content cites, and the words of its binding
// labels that are not keys.
func CitedKeys(c help.Content) ([]CitedKey, []CitedLabel) {
	var keys []CitedKey
	var labels []CitedLabel
	seen := map[string]bool{}
	push := func(k CitedKey) {
		id := k.Key + "\x00" + k.Section + "\x00" + k.Source + "\x00" + strings.Join(k.Scopes, ",")
		if !seen[id] {
			seen[id] = true
			keys = append(keys, k)
		}
	}

	for _, text := range []string{c.Description} {
		for _, name := range proseKeys(text, false) {
			push(CitedKey{Key: name, Source: "the description"})
		}
	}
	for _, kb := range c.KeyBindings {
		base, scopes := parseBindingKey(kb.Key)
		source := fmt.Sprintf("the binding %q", kb.Key)
		for _, tok := range bindingTokens(base) {
			if name, ok := helpKeyName(tok); ok {
				push(CitedKey{Key: name, Scopes: scopes, Source: source})
			} else {
				labels = append(labels, CitedLabel{Word: tok, Source: source})
			}
		}
		for _, name := range proseKeys(kb.Description, false) {
			push(CitedKey{Key: name, Scopes: scopes, Source: fmt.Sprintf("the description of the binding %q", kb.Key)})
		}
	}
	for _, s := range c.Sections {
		for _, name := range proseKeys(s.Body, true) {
			push(CitedKey{Key: name, Section: s.Title, Source: fmt.Sprintf("the section %q", s.Title)})
		}
	}
	return keys, labels
}

// HelpState is one state of a view the keys are tried in.
type HelpState struct {
	Name string
	// Scopes are the qualifiers this state answers to: the Images tab answers to
	// "Images", so "N (Images)" is tried there.
	Scopes []string
	// Typing marks a state with a text field focused: a printable key is typed
	// there, which changes the render whatever it is, so for such a key only
	// GetShortcuts counts.
	Typing bool
	// ExplicitOnly keeps the state out of the default pool: only a section that
	// names one of its scopes tries a key here. It is how a help text may cite
	// the keys of the viewer it opens.
	ExplicitOnly bool
	// Fresh builds the state. It is called again for every key, because Update
	// may touch what a copy of the model shares.
	Fresh     func(t *testing.T) tea.Model
	Render    func(tea.Model) string
	Shortcuts func(tea.Model) shortcut.Shortcuts
}

// HelpCheck says how to try the keys a help text cites.
type HelpCheck struct {
	States []HelpState
	// SectionScopes maps a section title to the scopes whose states may answer
	// for the keys its body cites (any of them). Without an entry, every
	// default state may.
	SectionScopes map[string][]string
	// NotKeys lists the words of binding labels that are not keys, each with the
	// reason it stays.
	NotKeys map[string]string
	// Exempt lists keys the view is not the one to answer, each with the
	// reason: the router's ctrl+p, the pager's own q.
	Exempt map[string]string
}

// Acts reports whether the key does something in the state.
func (c HelpCheck) Acts(t *testing.T, st HelpState, key string) bool {
	t.Helper()
	m := st.Fresh(t)
	if st.Shortcuts != nil && helpAdvertises(st.Shortcuts(m), key) {
		return true
	}
	if st.Typing && utf8.RuneCountInString(key) == 1 {
		return false
	}
	before := st.Render(m)
	next, cmd := m.Update(Key(key))
	return cmd != nil || st.Render(next) != before
}

// helpAdvertises reports whether a shortcut list names the key, splitting the
// composite spellings ("←→", "enter/esc", "y/n").
func helpAdvertises(shortcuts shortcut.Shortcuts, key string) bool {
	for _, s := range shortcuts {
		for _, part := range strings.Split(s.Key, "/") {
			for _, tok := range expandArrows(part) {
				if name, ok := helpKeyName(strings.TrimSpace(tok)); ok && name == key {
					return true
				}
			}
		}
	}
	return false
}

// expandArrows turns "←→" into "←" and "→": two keys written as one word.
func expandArrows(s string) []string {
	if utf8.RuneCountInString(s) > 1 && !strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ+") {
		var out []string
		for _, r := range s {
			out = append(out, string(r))
		}
		return out
	}
	return []string{s}
}

// Phantoms returns one sentence per cited key that nothing acts on, and per
// binding label that is neither a key nor declared in NotKeys. Empty means the
// help names only keys the view answers.
func (c HelpCheck) Phantoms(t *testing.T, content help.Content) []string {
	t.Helper()
	cited, labels := CitedKeys(content)
	memo := map[string]bool{}
	acts := func(st HelpState, key string) bool {
		id := st.Name + "\x00" + key
		if v, ok := memo[id]; ok {
			return v
		}
		v := c.Acts(t, st, key)
		memo[id] = v
		return v
	}
	anyActs := func(states []HelpState, key string) bool {
		for _, st := range states {
			if acts(st, key) {
				return true
			}
		}
		return false
	}
	answering := func(scopes []string, explicit bool) []HelpState {
		var out []HelpState
		for _, st := range c.States {
			if st.ExplicitOnly && !explicit {
				continue
			}
			if scopes == nil || slices.ContainsFunc(scopes, func(s string) bool { return slices.Contains(st.Scopes, s) }) {
				out = append(out, st)
			}
		}
		return out
	}

	var out []string
	for _, k := range cited {
		if _, ok := c.Exempt[k.Key]; ok {
			continue
		}
		switch {
		case k.Section != "":
			scopes := c.SectionScopes[k.Section]
			if scopes == nil {
				if !anyActs(answering(nil, false), k.Key) {
					out = append(out, fmt.Sprintf("%s cites %q, which the view does not act on", k.Source, k.Key))
				}
				continue
			}
			if !anyActs(answering(scopes, true), k.Key) {
				out = append(out, fmt.Sprintf("%s cites %q, which does nothing in %s", k.Source, k.Key, strings.Join(scopes, " or ")))
			}
		case len(k.Scopes) > 0:
			for _, s := range k.Scopes {
				states := answering([]string{s}, false)
				if len(states) == 0 {
					out = append(out, fmt.Sprintf("%s is qualified by %q, which no state of the check answers to", k.Source, s))
				} else if !anyActs(states, k.Key) {
					out = append(out, fmt.Sprintf("%s cites %q for %s, where it does nothing", k.Source, k.Key, s))
				}
			}
		default:
			if !anyActs(answering(nil, false), k.Key) {
				out = append(out, fmt.Sprintf("%s cites %q, which the view does not act on", k.Source, k.Key))
			}
		}
	}
	for _, l := range labels {
		if _, ok := c.NotKeys[l.Word]; !ok {
			out = append(out, fmt.Sprintf("%s starts with %q, which is neither a key nor a declared label", l.Source, l.Word))
		}
	}
	return out
}

// AssertHelpKeysAreBound fails the test once per phantom key.
func (c HelpCheck) AssertHelpKeysAreBound(t *testing.T, content help.Content) {
	t.Helper()
	for _, msg := range c.Phantoms(t, content) {
		t.Error(msg)
	}
}
