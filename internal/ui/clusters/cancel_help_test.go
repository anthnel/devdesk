package clusters

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-64a2 (DEVDESK-988), step C4 (plan D21): the help of `:clusters` says where a creation in progress is
// stopped (in `:jobs`; the `K` of this view stops a cluster since OC-70, never a creation), and every sentence
// of the cancellation keeps its lead in 80 columns and reads without colour.

const wantHelpSentence = "A creation in progress is stopped from :jobs. What it had made is deleted; this view says how it ended and, if something is left, how to finish."

func TestTheHelpOfClustersSaysWhereACreationIsStopped(t *testing.T) {
	for name, m := range map[string]Model{
		"the clusters": loaded(t, threeClusters()...),
		"the nodes":    openedDev(t),
	} {
		t.Run(name, func(t *testing.T) {
			var creating string
			for _, s := range m.GetHelpContent().Sections {
				if s.Title == "Creating a cluster" {
					creating = words(s.Body)
				}
			}
			if creating == "" {
				t.Fatal("the help has no \"Creating a cluster\" section")
			}
			if !strings.Contains(creating, wantHelpSentence) {
				t.Errorf("the section \"Creating a cluster\" lacks the sentence %q:\n%s", wantHelpSentence, creating)
			}
			// The old promise is false now: a creation that started can be stopped, from :jobs.
			if strings.Contains(strings.ToLower(creating), "cannot be stopped") {
				t.Errorf("the section still says a creation cannot be stopped:\n%s", creating)
			}
		})
	}
}

// A creation in progress is stopped from :jobs: the section about creating still says so, and does not say that
// K of this view stops it. K is bound here since OC-70, for a stop, a start and a deletion of a whole cluster.
func TestTheCreatingSectionStillSendsTheCancelToJobs(t *testing.T) {
	var creating string
	for _, s := range loaded(t, threeClusters()...).GetHelpContent().Sections {
		if s.Title == "Creating a cluster" {
			creating = s.Body
		}
	}
	if creating == "" {
		t.Fatal("the help has no \"Creating a cluster\" section")
	}
	if !strings.Contains(words(creating), wantHelpSentence) {
		t.Errorf("the section \"Creating a cluster\" lacks the sentence %q:\n%s", wantHelpSentence, creating)
	}
	if regexp.MustCompile(`\bK\b`).MatchString(creating) {
		t.Errorf("the section about creating names the key K, which stops a cluster here and never a creation:\n%s", creating)
	}
}

// ── Every sentence keeps its lead at 80 columns and reads without colour ─────

type stateSentence struct {
	name string
	m    Model
	want string // the whole sentence
}

// lastLine is the last line of the footer at that width, stripped of colour.
func lastLine(m Model, width int) string {
	lines := strings.Split(strings.TrimRight(stripped(m.RenderFooter(width)), "\n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func cancellationStates(t *testing.T) []stateSentence {
	t.Helper()
	useNow(t, startAt.Add(36*time.Second))
	var out []stateSentence

	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	out = append(out, stateSentence{"the line while it stops", feed(t, loaded(t), reg.changed(ctxName)), cancellingLine("dev", "6s")})

	bilan := fed(t, loadedOn(t, fakeBackend()))
	bilan, _ = received(t, bilan, ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Err: interrupted("dev"), Started: true, Undone: true})
	out = append(out, stateSentence{"the bilan", bilan, wantCancelledBilan})

	out = append(out,
		stateSentence{"V1", cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true).m, wantLeftoverV1},
		stateSentence{"V3", cancelledCreation(t, true, failedUndo(), nil, true).m, wantLeftoverV3},
	)
	v4 := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	v4.reg.deletion("elsewhere", "dev")
	out = append(out, stateSentence{"V4", feed(t, v4.m, v4.reg.changed(ctxName)), wantLeftoverV4})

	back := compensated(t)
	cameBack, _ := afterDelay(t, back.m, back, devPartial())
	out = append(out, stateSentence{"came back", cameBack, wantCameBack})

	greyBack := compensated(t)
	greyBack.reg.deletion("elsewhere", "dev")
	greyed, _ := afterDelay(t, feed(t, greyBack.m, greyBack.reg.changed(ctxName)), greyBack, devPartial())
	out = append(out, stateSentence{"came back, D greyed", greyed, wantCameBackGrey})

	wonReg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	won := fed(t, loadedOn(t, fakeBackend(clusterOf("dev", 1, 0))))
	won = feed(t, won, wonReg.changed(ctxName))
	won, _ = received(t, won, ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Started: true})
	out = append(out, stateSentence{"won the race", won, wantWonTheRace})

	deleteReg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	stopping, _ := onDev(t, deleteReg)
	refused, _ := press(t, stopping, keymap.Delete)
	out = append(out, stateSentence{"D while it stops", refused, wantBeingCancelled})
	return out
}

func TestEveryCancellationSentenceKeepsItsLeadAt80Columns(t *testing.T) {
	for _, st := range cancellationStates(t) {
		t.Run(st.name, func(t *testing.T) {
			lead, _, _ := strings.Cut(st.want, " — ")
			got := lastLine(st.m, 80)
			if !strings.Contains(got, lead) {
				t.Errorf("the footer at 80 columns is %q, want the lead %q", got, lead)
			}
			if w := lineWidth(got); w > 80 {
				t.Errorf("the footer line is %d cells wide, over 80", w)
			}
		})
	}
}

// The sentence is words and marks: stripped of every colour it is the whole of what was said.
func TestTheCancellationIsReadableWithoutColour(t *testing.T) {
	for _, st := range cancellationStates(t) {
		t.Run(st.name, func(t *testing.T) {
			// The activity dot, when there is one, is a mark in front of the words, not a word.
			got := strings.TrimSpace(strings.TrimLeft(lastLine(st.m, 160), "●○"))
			if got != st.want {
				t.Errorf("without colour the footer says %q, want %q", got, st.want)
			}
		})
	}
}

// No state names the tool (G10): the sentences are the user's, the tool is a datum.
func TestNoStateOfTheCancellationNamesTheTool(t *testing.T) {
	for _, st := range cancellationStates(t) {
		if toolWord.MatchString(st.want) || toolWord.MatchString(lastLine(st.m, 160)) {
			t.Errorf("%s: a text of the cancellation names the tool: %q", st.name, lastLine(st.m, 160))
		}
	}
}
