// Package keymap declares the application's keyboard vocabulary.
//
// It does not read any key and does not depend on bubbletea: it is a list of
// strings, and its only role is to be the reference the tests check the code
// against (keymap_test.go). Without this reference, key consistency is a
// convention that nothing verifies — which is exactly the state §3.26 found:
// 184 bindings, 16 collisions.
//
// # Three disjoint namespaces
//
//   - An UPPERCASE letter is an action, and its meaning is global to the
//     application. `D` deletes, in every view, whatever "delete" means
//     wherever you are.
//   - A lowercase letter is a filter or a display toggle. It changes
//     nothing, so its meaning can be local and two views can use the same
//     letter without contradicting each other.
//   - Everything else (arrows, esc, enter, tab, space, `/`, `.`, `?`, `:`) is
//     structural and never changes.
//
// # Why Shift carries the actions
//
// This isn't a matter of taste, it's the real budget of a terminal:
//
//	Ctrl+letter  : only encodes ASCII 0x40-0x5F, and the tty confiscates
//	               four of them (ctrl+i = TAB, ctrl+m = Enter, ctrl+j = LF,
//	               ctrl+h = Backspace). ctrl+a and ctrl+b are screen's and
//	               tmux's prefixes, ctrl+c/ctrl+d are SIGINT and EOF,
//	               ctrl+s/ctrl+q are flow control.           → ~14 left
//	Alt+key      : Option is not Meta on macOS unless the user enables it;
//	               the application receives nothing.                → 0
//	Ctrl+Shift   : the control code erases case — ctrl+a and ctrl+shift+a
//	               both emit 0x01. Telling them apart requires the Kitty
//	               keyboard protocol or modifyOtherKeys. Bubble Tea v2.1.1
//	               always enables the basic Kitty disambiguation and
//	               modifyOtherKeys=2, and DevDesk sets nothing in
//	               View.KeyboardEnhancements, so a terminal that supports
//	               either may report these keys as distinct. Many do not,
//	               and the emulator claims the common ones first:
//	               ctrl+shift+c/v/t/w/n are copy, paste, tab, close, window.
//	               The vocabulary must not depend on any of it (Rule 101).
//	                                                                  → 0
//	Shift+letter : no constraint. Works on every emulator, every platform,
//	               through SSH and tmux.                             → 26
//
// Shift+letter IS a two-key combination: two fingers, no accidental firing.
// It carries the vocabulary not by default, but because the two other
// families are crippled or unusable.
package keymap

import (
	"maps"
	"sort"
	"strings"
)

// The 25 actions. About forty actions used to exist for 26 letters: the
// rule only holds after merging synonyms (Kill = stop and kill,
// Delete = delete and remove, Terminal = terminal and shell) and because
// display toggles are excluded from the count.
const (
	New      = "N" // Create a resource from this context
	Edit     = "E" // Edit the selected resource
	Delete   = "D" // Delete the selected resource
	Rename   = "M" // Rename (mv)
	Scan     = "S" // Scan the selected target
	ScanAll  = "A" // Scan everything (modal: "purge the cache first" checkbox)
	Fetch    = "F" // Catch up with the source: fetch + fast-forward, or follow a stream
	Clone    = "C" // Enter clone selection
	Terminal = "T" // Open a terminal or shell
	IDE      = "O" // Open in the configured IDE
	Web      = "W" // Open a URL in the browser
	Logs     = "L" // Open the logs
	Pager    = "V" // Open in the system pager
	Kill     = "K" // Stop, kill (modal: Stop / Restart, or SIGKILL)
	Prune    = "P" // Remove unused resources
	Browser  = "B" // Open the multi-registry browser
	Get      = "G" // Pull (get) the image or tag
	Auth     = "U" // Login / logout of the registry — toggles based on the row's state
	Exclude  = "X" // Exclude — add to .gitleaksignore
	Requests = "R" // Open merge requests · PRs
	Issues   = "I" // Open issues
	Diagnose = "H" // Open network diagnostics on this target
	// Jump took J from the free letters: it opens the selected row's related
	// resource in the view that owns it — the image a container runs, from
	// Containers, and the containers of an image or a volume, from the OCI Images and Volumes tabs.
	Jump = "J" // Jump to the related resource in its own view
	// Copy is `Y` — yank. The letter was free even though a modal uses it
	// for "Yes": a modal claims every key before the view sees it, so the
	// two are never reachable at the same time.
	Copy = "Y" // Copy the obvious thing to the clipboard — a path, a document's content, the MCP connect command
	// Publish took Z from the free letters: it sends local work to the remote it
	// follows, and nothing else. The git view's first use is the push of the
	// current branch, fast-forward only, after a confirmation. It is named for
	// the family rather than for git, so a later view that publishes something
	// else (a template, a tag) reuses the letter instead of spending Q.
	Publish = "Z" // Publish local work to the remote it follows, never forcing
)

// CommandMode opens the command palette, from anywhere — including from a
// focused text field.
//
// ctrl+p, and not ctrl+: : ":" is 0x3A, outside the 0x40-0x5F range Ctrl
// encodes, so "ctrl+:" never reaches the application. The fallback was
// alt+:, which has the opposite flaw: on Terminal.app and iTerm2,
// Option+Shift+; emits a literal character and the key doesn't arrive
// either. ctrl+p is free throughout the application, is not a tty control
// character, is not the prefix of any multiplexer, and its meaning is
// already learned — command palette.
const CommandMode = "ctrl+p"

// Refresh is the one Ctrl key that reads again: ctrl+r detects and lists again, and does nothing
// else. A sentence that tells the user to press it spells it through this name, never as a literal.
const Refresh = "ctrl+r"

// Space is the space key as KeyPressMsg.String() reports it in bubbletea v2
// ("space"). Code matches it through this name, never through a literal.
const Space = "space"

// actions maps each action key to its meaning. This is the table the tests
// check the code against; the table in §3.26 is its readable form.
var actions = map[string]string{
	New:      "Create a resource from this context",
	Edit:     "Edit the selected resource",
	Delete:   "Delete the selected resource",
	Rename:   "Rename",
	Scan:     "Scan the selected target",
	ScanAll:  "Scan everything",
	Fetch:    "Catch up with the source",
	Clone:    "Enter clone selection",
	Terminal: "Open a terminal or shell",
	IDE:      "Open in the configured IDE",
	Web:      "Open a URL in the browser",
	Logs:     "Open the logs",
	Pager:    "Open in the system pager",
	Kill:     "Stop or kill",
	Prune:    "Remove unused resources",
	Browser:  "Open the multi-registry browser",
	Get:      "Pull the image or tag",
	Auth:     "Log in or out of the registry",
	Exclude:  "Exclude — add to .gitleaksignore",
	Requests: "Open merge requests · PRs",
	Issues:   "Open issues",
	Diagnose: "Open network diagnostics on this target",
	Jump:     "Jump to the related resource in its own view",
	Copy:     "Copy the obvious thing to the clipboard",
	Publish:  "Publish local work to its remote",
}

// Actions returns a copy of the key → meaning table.
func Actions() map[string]string {
	out := make(map[string]string, len(actions))
	maps.Copy(out, actions)
	return out
}

// IsAction reports whether a key belongs to the action vocabulary.
func IsAction(key string) bool {
	_, ok := actions[key]
	return ok
}

// modalKeys are the shortcuts of a confirmation modal.
//
// This is a fourth namespace, and it is disjoint from the other three by
// mode rather than by case: a modal claims every key before the view sees
// it (priority 1 in every handleKeyMsg), so `N` cannot mean "create" there
// — the view underneath receives nothing. Same argument as for InEditMode.
//
// They are declared here because the §3.26 survey had not seen them, and
// an uppercase letter bound without a declaration is indistinguishable
// from drift.
var modalKeys = map[string]string{
	"y": "Yes", "Y": "Yes",
	"n": "No", "N": "No",
}

// ModalKeys returns the modal shortcuts.
func ModalKeys() map[string]string {
	out := make(map[string]string, len(modalKeys))
	maps.Copy(out, modalKeys)
	return out
}

// IsModalKey reports whether a key is a modal shortcut.
func IsModalKey(key string) bool {
	_, ok := modalKeys[key]
	return ok
}

// free lists the uppercase letters no action occupies. They are declared
// rather than left to be inferred: the next addition must know where to
// pick from without redoing the survey, and an action that settles
// somewhere other than here is a duplicate that goes unnoticed.
// H came back here with §3.47 (it used to trace the route, removed because
// it answered for the Docker VM rather than for the machine, D57) and left
// again with Diagnose (§3.66): a good semantic fit for "look closer at this
// target's network path." A letter an action has just freed up is
// re-declared free, otherwise it stays reserved for a use that no longer
// exists. J left with Jump (a container's image, opened in the OCI view, and the containers of an image or a volume, opened in the Containers view).
// Z left with Publish. Q is the last letter, and it is not available for a
// write: it sits next to `q`, which quits, and a capital typed by mistake must
// never change something (decision of the git view's key table, gitgraph.go).
// It stays here for a read, a filter-like opening or a choice that changes
// nothing. That rule is held only on the git view's table
// (TestPublishSpendsOneOfTheTwoLastLetters scans gitBindings): the vocabulary
// has no notion of "write" to test it against, so a view that binds Q for a
// write is caught by review, not by a test.
var free = []string{"Q"}

// Free returns the still-available uppercase letters, sorted.
func Free() []string {
	out := append([]string(nil), free...)
	sort.Strings(out)
	return out
}

// Surface is a screen, its files, and the lowercase letters it uses.
//
// Path is what ties a file to its surface, and it is there so the
// declaration is checkable: without it, "these letters are local to this
// view" is verified by merging every list, and `l` declared for netdiag
// would excuse `l` in the registries. Matching is done on the longest
// prefix, so netdiag/ports can narrow down netdiag.
type Surface struct {
	Name string
	Path string
	Keys []string
}

// localToggles inventories the lowercase letters used as display or filter
// toggles. They change nothing, so their meaning is local and the same
// letter can serve twice without contradiction — `l` is the protocol in
// netdiag and the LOW severity in security.
//
// A file that matches no surface is entitled to no lowercase letter at
// all: that is the default, and it is what makes the list worth keeping
// up to date.
var localToggles = []Surface{
	// g is "Group by project" here (OC-57): it orders the list by Compose project, then by name.
	{"containers", "ui/containers/", []string{"r", "p", "s", "t", "u", "z", "g"}},
	// d lays a diff out in two columns or in one (GG-40); a shows a diff of the git view with every line of its file or with the changed lines only (GG-42).
	{"viewer", "ui/viewer/", []string{"f", "c", "w", "v", "t", "n", "g", "s", "m", "d", "a"}},
	{"netdiag/ports", "ui/netdiag/ports_model.go", []string{"t", "u", "l", "e", "n", "z"}},
	{"netdiag/checks", "ui/netdiag/", []string{"p"}},
	// The Images tab of the OCI view: unused, dangling, reset, and `m`, which reveals the
	// masked values of an image's Layers level (OC-41). The registry browser's files
	// (browser_) have the longer prefix and keep their one letter.
	{"oci/images", "ui/oci_resources/", []string{"u", "d", "z", "m"}},
	{"oci/browser", "ui/oci_resources/browser_", []string{"r"}},
	// g is "Group by fix" here (DEVDESK-754): it switches the CVE list between one
	// row per finding and one row per cause. The key means go-to or find in the
	// viewer, workspaces and the explorer; each surface declares its own.
	{"security/findings", "ui/security/", []string{"c", "h", "m", "l", "p", "g"}},
	// g opens the fuzzy-find prompt across the whole workspaces tree. Same
	// justification as the viewer's g: the jump takes an argument (the typed
	// query), which is not a role home/end/G could ever cover.
	{"workspaces", "ui/workspaces/", []string{"g"}},
	// The same prompt over the forge index: every namespace and repository
	// the session can see, at any depth.
	{"forge/explorer", "ui/forge/explorer/", []string{"g"}},
}

// LocalToggles returns the declared surfaces.
func LocalToggles() []Surface {
	return append([]Surface(nil), localToggles...)
}

// SurfaceFor ties a file path to its surface, by longest prefix. The
// second return says whether a surface was found.
func SurfaceFor(path string) (Surface, bool) {
	var best Surface
	found := false
	for _, s := range localToggles {
		if !strings.Contains(path, s.Path) {
			continue
		}
		if !found || len(s.Path) > len(best.Path) {
			best, found = s, true
		}
	}
	return best, found
}

// Exception is a key that deviates from the vocabulary, with its reason.
type Exception struct {
	Key     string
	Surface string
	Why     string
}

// exceptions are the accepted deviations. They are written here
// because §3.26 requires it: an undeclared exception is indistinguishable
// from drift, and the next survey would "fix" it.
var exceptions = []Exception{
	{
		Key:     "o",
		Surface: "security/results/ci-tab",
		Why: "Ouvrir le pipeline résolu par le forge. Même raison que `c` : " +
			"l'action n'existe que sur un onglet, et brûler une des trois " +
			"dernières majuscules libres pour ça coûterait plus que ça ne " +
			"rapporte. `o` plutôt qu'une autre lettre parce qu'il veut déjà " +
			"dire « ouvrir ce que cet écran désigne » dans l'état détail de " +
			"la même vue, où il ouvre la référence d'un finding.",
	},
	{
		Key:     "ctrl+y",
		Surface: "oci/launch-form",
		Why: "Copier la commande docker run. Même raison, et ctrl+y ne heurte " +
			"aucun caractère de contrôle utilisé ailleurs.",
	},
	{
		Key:     "ctrl+o",
		Surface: "security/results/remediation-tab",
		Why: "Write the chosen base images into the Dockerfiles. The action " +
			"exists on one tab, so a global capital would cost more than it " +
			"returns. ^O is Write Out in nano; bubbletea puts the terminal in " +
			"raw mode, which switches off the only other job ^O has in a tty " +
			"(discard output). The obvious alternatives are taken: ctrl+w closes " +
			"a browser or web-terminal tab, ctrl+s is flow control, and ctrl+d is " +
			"end-of-file.",
	},
	{
		Key:     "ctrl+o",
		Surface: "security/details",
		Why: "Apply the built-in fix of the finding shown in the :sec detail. It is " +
			"the same act as the Misconfigurations tab's ctrl+o, with the same write " +
			"and the same confirmation, which defaults to No: the key never writes " +
			"on its own. The entry is separate from the tab's because the exceptions " +
			"are keyed by key and surface, and the next survey must tell the uses of " +
			"ctrl+o apart. No letter of the vocabulary fits, and the detail's own " +
			"letters are taken (W, Y, X).",
	},
	{
		Key:     "ctrl+o",
		Surface: "netdiag/trace",
		Why: "Open the \"Trace from\" selector (this machine or a running container) on " +
			"the Diagnostics trace sub-level. The action exists on one screen, so a " +
			"global capital would cost more than it returns. It opens a chooser and " +
			"changes nothing by itself, unlike the remediation tab's ctrl+o, which " +
			"writes files. No letter of the vocabulary fits, and ctrl+o is the one " +
			"chord left that no terminal claims.",
	},
	{
		Key:     "tab",
		Surface: "app/command-line",
		Why: "Complete the highlighted suggestion. The command palette has no tabs " +
			"and no fields, so tab's usual jobs (Rule 135: switch tabs, never " +
			"move between fields) do not exist there, and completing is what " +
			"tab means in every shell. Nothing is run: enter does that.",
	},
	{
		Key:     "tab",
		Surface: "fuzzy/finder",
		Why: "Switch the g prompt (ws and ge) between fuzzy and exact matching. " +
			"The prompt is a single query line with no tabs and no fields, so " +
			"tab's usual jobs (Rule 135: switch tabs, never move between fields) " +
			"do not exist there, and it is the one key that flips the prompt " +
			"without typing into the query.",
	},
}

// DeclaredExceptions returns the declared exceptions.
func DeclaredExceptions() []Exception {
	return append([]Exception(nil), exceptions...)
}

// IsException reports whether a key is a declared exception on a surface.
func IsException(key string) bool {
	for _, e := range exceptions {
		if e.Key == key {
			return true
		}
	}
	return false
}
