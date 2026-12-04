package clusters

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/clipboard"
	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `Y` on a cluster of the list opens a choice and copies a line for THAT cluster, `export KUBECONFIG='<path>'`
// for "Use this cluster only" (the line these tests read), and never the content of the kubeconfig.
//
// Decisions the tests hold:
//   - the path is recomputed when a line is picked from the home of this machine and the validated name
//     (cluster.KubeconfigPath), never taken from ClusterRow.Kubeconfig, whose own comment forbids it;
//   - `Y` does no file I/O of its own: the row's Origin, read at list time, is what greys it;
//   - the clipboard is written in a Cmd (Rule 110), the footer is set when the answer comes back.

// ── The line ─────────────────────────────────────────────────────────────────

// TestExportLineQuotesThePathForAPOSIXShell is criterion 3: the path is always between single quotes, a
// quote inside it is closed, escaped and reopened, and everything else a shell reads is left as it is.
func TestExportLineQuotesThePathForAPOSIXShell(t *testing.T) {
	for _, tc := range []struct{ name, path, want string }{
		{"a plain path", "/home/u/.kube/devdesk-dev.yaml", `export KUBECONFIG='/home/u/.kube/devdesk-dev.yaml'`},
		{"a space", "/home/a b/.kube/devdesk-dev.yaml", `export KUBECONFIG='/home/a b/.kube/devdesk-dev.yaml'`},
		{"an apostrophe", "/home/o'neil/.kube/devdesk-dev.yaml", `export KUBECONFIG='/home/o'\''neil/.kube/devdesk-dev.yaml'`},
		{"two apostrophes in a row", "/home/''/x", `export KUBECONFIG='/home/'\'''\''/x'`},
		{"a dollar", "/home/$HOME/.kube/x", `export KUBECONFIG='/home/$HOME/.kube/x'`},
		{"a command substitution", "/home/$(touch pwned)/x", `export KUBECONFIG='/home/$(touch pwned)/x'`},
		{"a backtick", "/home/`touch pwned`/x", "export KUBECONFIG='/home/`touch pwned`/x'"},
		{"a double quote", `/home/"x"/y`, `export KUBECONFIG='/home/"x"/y'`},
		{"shell operators", "/home/a&b|c>d<e/y", `export KUBECONFIG='/home/a&b|c>d<e/y'`},
		{"globs, a tilde and a bang", "/home/*?[a]~!/y", `export KUBECONFIG='/home/*?[a]~!/y'`},
		{"letters that are not ASCII", "/home/josé/日本/y", `export KUBECONFIG='/home/josé/日本/y'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := exportLine(tc.path)
			if !ok {
				t.Fatalf("exportLine(%q) refused a path a shell can be given", tc.path)
			}
			if got != tc.want {
				t.Errorf("exportLine(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

// A line that is pasted into a terminal must be one line that says what it says: a control or format
// character (a new line that would run the next command, an escape sequence, a bidirectional mark that
// reorders what the user reads), the separator of the KUBECONFIG list (the path would split in two) and a
// backslash (fish reads it between apostrophes) make the path one DevDesk refuses to copy.
func TestExportLineRefusesAPathThatCannotBePastedSafely(t *testing.T) {
	for _, tc := range unsafePaths {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := exportLine(tc.path)
			if ok {
				t.Errorf("exportLine(%q) = %q, true: a path with a control or format character must be refused", tc.path, got)
			}
			if got != "" {
				t.Errorf("exportLine(%q) returned the line %q with ok false: the refusal must return no text to copy", tc.path, got)
			}
		})
	}
}

// ── The key ──────────────────────────────────────────────────────────────────

// TestYCopiesTheExportOfThisCluster is criterion 3: Y opens a choice and writes nothing; "Use this cluster
// only" then puts exactly the line of the cluster under the cursor on the clipboard, whichever it is, and
// the footer says which cluster at level Info.
func TestYCopiesTheExportOfThisCluster(t *testing.T) {
	for _, name := range []string{"dev", "ci"} {
		t.Run(name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m, home := listedWithKubeconfigs(t, "dev", "ci")
			m = selectName(t, m, name)

			m = yOpensChoice(t, m)
			if got := rec.Items(); len(got) != 0 {
				t.Fatalf("Y wrote to the clipboard before anything was chosen: %q", got)
			}
			m, cmd := pickedCmd(t, m, keysOnly...)
			if got := rec.Items(); len(got) != 0 {
				t.Fatalf("the clipboard was written in Update: %q (Rule 110: the write is a Cmd)", got)
			}
			if cmd == nil {
				t.Fatal("picking a line on a cluster that has a kubeconfig returned no Cmd")
			}
			m, _ = run(t, m, cmd)

			want := []string{exportOf(home, name)}
			if got := rec.Items(); !reflect.DeepEqual(got, want) {
				t.Errorf("the clipboard received %q, want exactly %q", got, want)
			}
			if got, want := m.footer.Text(), "Copied: only '"+name+"' in KUBECONFIG — paste it in your terminal"; got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelInfo {
				t.Errorf("footer level = %v, want Info", m.footer.Level())
			}
			if toolWord.MatchString(m.footer.Text()) {
				t.Errorf("the footer %q names the cluster tool (guard G10)", m.footer.Text())
			}
		})
	}
}

// Criterion 3, "and never the content of the kubeconfig": the file holds a client key, the clipboard
// holds one line that points at it.
func TestYNeverCopiesTheContentOfTheKubeconfig(t *testing.T) {
	rec := useClipboard(t, nil)
	m, _ := listedWithKubeconfigs(t, "dev")

	m, msgs := pressY(t, m)

	items := rec.Items()
	if len(items) != 1 {
		t.Fatalf("the clipboard received %d writes, want 1", len(items))
	}
	for _, text := range []string{items[0], m.footer.Text()} {
		for _, secret := range []string{canary.Value, "client-key-data", "apiVersion"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q holds %q, a word of the content of the kubeconfig", text, secret)
			}
		}
	}
	if strings.ContainsAny(items[0], "\n\r") {
		t.Errorf("the copied text %q is more than one line", items[0])
	}
	// The message that comes back reports who and whether, never what: a message is what ends up in a log.
	got, ok := firstOf[KubeconfigExportCopiedMsg](msgs)
	if !ok {
		t.Fatalf("picking a line produced %v, want a KubeconfigExportCopiedMsg", msgs)
	}
	if got.Cluster != "dev" || got.Err != nil {
		t.Errorf("the message is %+v, want the cluster %q and no error", got, "dev")
	}
	for _, msg := range msgs {
		// The answers of the choice name their button; only the report of the write must not carry the line.
		if _, ok := msg.(KubeconfigExportCopiedMsg); !ok {
			continue
		}
		if text := fmt.Sprintf("%+v %#v", msg, msg); strings.Contains(text, "KUBECONFIG") || strings.Contains(text, ".kube") {
			t.Errorf("the message %T carries the copied line or its path: %s", msg, text)
		}
	}
}

// The path is the home of this machine and the validated name of the row, as cluster.KubeconfigPath
// builds it. ClusterRow.Kubeconfig is a display read at list time and carries no authority: a row that
// says otherwise changes nothing about what is copied.
func TestYComputesThePathAgainAndDoesNotTrustTheRow(t *testing.T) {
	rec := useClipboard(t, nil)
	home := isolateHome(t)
	writeKubeconfigs(t, home, "dev")
	row := rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)
	row.Kubeconfig = "/etc/shadow"
	m := loadedWith(t, modelAtHome(t), prereqOK(), row)

	pressY(t, m)

	if got, want := rec.Items(), []string{exportOf(home, "dev")}; !reflect.DeepEqual(got, want) {
		t.Errorf("the clipboard received %q, want %q: the path comes from the home and the name, not from the row", got, want)
	}
}

// A name the validated rule refuses has a zero Ref: there is no path to compute for it, whatever the row
// claims, and the name as a display string must never be spliced into a path.
func TestYNeverCopiesAPathBuiltFromAnUnvalidatedName(t *testing.T) {
	rec := useClipboard(t, nil)
	bad := clusterOf("../../etc/passwd", 1, 0) // zero Ref: ParseName refuses it
	if !bad.Ref.IsZero() {
		t.Fatal("the test needs a cluster whose name the rule refuses")
	}
	m := loaded(t, rowOf(bad, cluster.OriginDevDesk))

	// The choice opens (the availability reads the Origin, not the name); the refusal is made at the pick of
	// either line, and the one thing that must not happen is a copy.
	m, _ = press(t, m, "Y")
	if !choiceIsOpen(m) {
		t.Fatalf("Y opened no choice (footer %q)", m.footer.Text())
	}
	for _, keys := range [][]string{keysAdd, keysOnly} {
		next, _ := answerChoice(t, m, keys...)
		if got := rec.Items(); len(got) != 0 {
			t.Fatalf("the clipboard received %q for a cluster with no validated name", got)
		}
		if next.footer.Level() != components.LevelWarning || next.footer.Text() == "" {
			t.Errorf("a refusal must say so at level Warn, got %q at %v", next.footer.Text(), next.footer.Level())
		}
	}
}

// ── The availability of Y (Rule 130): one computation, read by the header and by the handler ──

func TestYAvailability(t *testing.T) {
	const (
		noCluster = "No cluster selected"
		noFile    = "DevDesk has no kubeconfig for this cluster"
		goBack    = "Go back to the list of clusters first"
	)
	devRow := func(origin cluster.Origin) ClusterRow { return rowOf(clusterOf("dev", 1, 0), origin) }

	for _, tc := range []struct {
		name  string
		build func(t *testing.T) Model
		want  string // the reason it is greyed with; "" when it acts
	}{
		{"an empty list", func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOK()) }, noCluster},
		{"before any answer", newModel, noCluster},
		{"inside a cluster", openedDev, goBack},
		{"a cluster the file system says is not DevDesk's", func(t *testing.T) Model { return loaded(t, devRow(cluster.OriginOther)) }, noFile},
		{"a cluster whose file is not there, read by the list", func(t *testing.T) Model {
			return listedBy(t, newModel(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())
		}, noFile},
		// Not knowing is not knowing that it is a no (the Origin column shows a dash for it).
		{"a cluster whose file could not be read", func(t *testing.T) Model { return loaded(t, devRow(cluster.OriginUnknown)) }, ""},
		{"a cluster with a dedicated file", func(t *testing.T) Model { return loaded(t, devRow(cluster.OriginDevDesk)) }, ""},
		{"a dedicated file, read by the list", func(t *testing.T) Model {
			m, _ := listedWithKubeconfigs(t, "dev")
			return m
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m := tc.build(t)

			if got := m.availability().Copy.Reason; got != tc.want {
				t.Fatalf("availability().Copy.Reason = %q, want %q", got, tc.want)
			}
			if tc.want != "" {
				checkRefusal(t, m, "Y", tc.want) // header greyed, footer Warn with that reason, only the expiry as a Cmd
				if got := rec.Items(); len(got) != 0 {
					t.Errorf("a refused Y wrote %q to the clipboard", got)
				}
				return
			}
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "Y") {
				t.Error("Y is greyed in the header while the handler acts")
			}
			pressY(t, m)
			if got := rec.Items(); len(got) != 1 {
				t.Errorf("Y copied %d times, want once", len(got))
			}
		})
	}
}

// Y is the same key in every state and only its greying changes (Rule 130).
func TestTheKeysOfTheShortcutColumnDoNotChangeWithY(t *testing.T) {
	greyed := loaded(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginOther))
	acting := loaded(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
	want := testutil.ShortcutKeys(greyed.GetShortcuts())
	if got := testutil.ShortcutKeys(acting.GetShortcuts()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the keys are %v when Y acts and %v when it is greyed: a key is greyed, never dropped", got, want)
	}
	if !testutil.HasShortcut(greyed.GetShortcuts(), "Y") || !testutil.HasShortcut(acting.GetShortcuts(), "Y") {
		t.Error("Y is not advertised in one of the states")
	}
}

// ── What Y does not do ───────────────────────────────────────────────────────

// Y asks the engine and the tool nothing: it copies what the list already read.
func TestYReadsNothingFromTheBackend(t *testing.T) {
	useClipboard(t, nil)
	home := isolateHome(t)
	writeKubeconfigs(t, home, "dev")
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := listedBy(t, modelAtHome(t), fake, prereqOK())
	lists, detects, calls := fake.ListCalls(), fake.DetectCalls(), len(fake.Calls())

	m, msgs := pressY(t, m)

	for _, msg := range msgs {
		switch msg.(type) {
		case ClustersListedMsg, shared.ClusterPrerequisitesRequestMsg:
			t.Errorf("Y produced %T: copying reads nothing again", msg)
		}
	}
	if m.listing {
		t.Error("Y started a read of the list")
	}
	if fake.ListCalls() != lists || fake.DetectCalls() != detects || len(fake.Calls()) != calls {
		t.Errorf("Y called the backend: list %d→%d, detect %d→%d, calls %d→%d",
			lists, fake.ListCalls(), detects, fake.DetectCalls(), calls, len(fake.Calls()))
	}
}

// ── A clipboard that fails ───────────────────────────────────────────────────

func TestAClipboardFailureIsAnErrorAndTheLogHoldsTheCauseNotTheLine(t *testing.T) {
	for name, keys := range map[string][]string{"add": keysAdd, "only": keysOnly} {
		t.Run(name, func(t *testing.T) {
			cause := errors.New("no clipboard provider on this machine")
			useClipboard(t, cause)
			logs := capturedLog(t)
			m, home := listedWithKubeconfigs(t, "dev")

			m, _ = answerChoice(t, yOpensChoice(t, m), keys...)

			if got, want := m.footer.Text(), "Could not reach the clipboard — check logs"; got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("footer level = %v, want Error", m.footer.Level())
			}
			if !strings.Contains(logs.String(), cause.Error()) {
				t.Errorf("the footer says check logs and the log does not hold the cause:\n%s", logs.String())
			}
			for _, leak := range []string{"KUBECONFIG", home, canary.Value} {
				if strings.Contains(logs.String(), leak) {
					t.Errorf("the log holds %q:\n%s", leak, logs.String())
				}
			}
		})
	}
}

// ── The footer draws the name safely ─────────────────────────────────────────

// Names come from the tool and the container labels: they are drawn through components.Printable, in the
// title of the choice and in the footer, cut to 20 cells so what follows the name is never the part that is
// cut.
func TestTheCopiedFootersDrawTheNameThroughPrintable(t *testing.T) {
	hostile := "de\x1b[31mv\u202e\n"
	printed := theme.TruncateWidth(components.Printable(hostile), 20)
	noUnprintable := func(t *testing.T, text string) {
		t.Helper()
		for _, r := range text {
			if r < 0x20 || r == 0x7f || r == 0x202e {
				t.Errorf("%q holds the unprintable %U", text, r)
			}
		}
	}

	t.Run("a failure", func(t *testing.T) {
		m, _ := step(t, newModel(t), KubeconfigExportCopiedMsg{Cluster: hostile, Err: errors.New("no clipboard")})
		noUnprintable(t, m.footer.Text())
	})

	// A cluster whose name holds an escape sequence and a bidirectional mark, with a valid reference (the
	// tool's own labels and the name it printed need not agree).
	row := ClusterRow{Cluster: cluster.Cluster{Name: hostile, Ref: mustParse("dev")}, Origin: cluster.OriginDevDesk}
	for name, tc := range map[string]struct {
		keys []string
		want string
	}{
		"the line that adds":     {keysAdd, "Copied: adds '" + printed + "' to KUBECONFIG — paste it in your terminal"},
		"the line that is alone": {keysOnly, "Copied: only '" + printed + "' in KUBECONFIG — paste it in your terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			useClipboard(t, nil)
			home := isolateHome(t)
			writeKubeconfigs(t, home, "dev")
			m := loadedWith(t, modelAtHome(t), prereqOK(), row)

			opened := yOpensChoice(t, m)
			noUnprintable(t, strings.ReplaceAll(ansi.Strip(opened.Render()), "\n", " "))
			m, _ = answerChoice(t, opened, tc.keys...)

			noUnprintable(t, m.footer.Text())
			if m.footer.Text() != tc.want {
				t.Errorf("footer = %q, want %q", m.footer.Text(), tc.want)
			}
		})
	}
}

// ── The path of this machine ─────────────────────────────────────────────────

// A home that is not a usable absolute path gives no path to copy: the choice of either line says so at Warn
// and writes nothing, whether the home is missing, unreadable or relative. The path is computed when a line
// is picked, so that is where the refusal is.
func TestYRefusesAHomeThatGivesNoSafePath(t *testing.T) {
	const reason = "The kubeconfig path cannot be copied safely"
	for _, tc := range []struct{ name, home string }{
		{"a relative home", "relative/home"},
		{"no home at all", ""},
	} {
		for pick, keys := range map[string][]string{choiceAdd: keysAdd, choiceOnly: keysOnly} {
			t.Run(tc.name+", "+pick, func(t *testing.T) {
				rec := useClipboard(t, nil)
				// Origin Unknown is what the list says when it cannot read the file: Y still acts there, and
				// meets the home only when it builds the path.
				m := loaded(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginUnknown))
				t.Setenv("HOME", tc.home)
				t.Setenv("USERPROFILE", tc.home)

				m = refusedAtThePick(t, m, keys...)

				if got := rec.Items(); len(got) != 0 {
					t.Errorf("the clipboard received %q", got)
				}
				if m.footer.Text() != reason || m.footer.Level() != components.LevelWarning {
					t.Errorf("footer = %q at %v, want %q at Warn", m.footer.Text(), m.footer.Level(), reason)
				}
			})
		}
	}
}

// ── The real clipboard is not reachable from a test ──────────────────────────

func TestTheRealClipboardIsNeverReachedByATest(t *testing.T) {
	if reflect.ValueOf(writeClipboard).Pointer() == reflect.ValueOf(clipboard.WriteAll).Pointer() {
		t.Fatal("writeClipboard is clipboard.WriteAll: TestMain must replace it, or a test writes to the machine's clipboard")
	}
}

// ── No word of the tool ──────────────────────────────────────────────────────

func TestNoTextOfYNamesTheTool(t *testing.T) {
	useClipboard(t, nil)
	m, _ := listedWithKubeconfigs(t, "dev")
	texts := []string{m.availability().Copy.Reason}
	for _, keys := range [][]string{keysAdd, keysOnly, keysCancel} {
		opened := yOpensChoice(t, m)
		texts = append(texts, ansi.Strip(opened.Render()), footerLine(opened))
		for _, s := range opened.GetShortcuts() {
			texts = append(texts, s.Key, s.Description)
		}
		after, _ := answerChoice(t, opened, keys...)
		texts = append(texts, after.footer.Text(), footerLine(after))
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("the text %q names the cluster tool (guard G10)", text)
		}
	}
}
