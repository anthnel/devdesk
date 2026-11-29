package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-53 (DEVDESK-868), criteria 2 and 4: `All N` then a verb applies it to EXACTLY the containers
// the preview showed, by their FULL IDs, through the batch of OC-52, with no `compose` argv and
// never the project name in an argv.

// ── Criterion 2: the verbs, the targets, the argv ──────────────────────────────────────────

// All four, then Stop, Restart or Start: one BatchActionRequestMsg carries the verb and the four
// members (full IDs, names, in list order); the engine receives `<verb> <full id>` four times, in
// that order, nothing else; the bilan is OC-52's.
func TestAllThenAVerbActsOnTheFourFrozenFullIDsInOrder(t *testing.T) {
	verbs := []struct {
		label string
		batch docker.BatchVerb
		argv  string
		past  string
	}{
		{"Stop", docker.BatchStop, "stop", "Stopped"},
		{"Restart", docker.BatchRestart, "restart", "Restarted"},
		{"Start", docker.BatchStart, "start", "Started"},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, v := range verbs {
			t.Run(v.label, func(t *testing.T) {
				members := shopMembers()
				fake := installScope(t, shape, verbsOnFull(v.argv, members...)...)
				o := &scopeOutcome{}
				m := selectNamed(t, scopeModel(t), "db") // any member opens the same scope

				m = o.runProject(t, m, scopeProject, 4, v.label)

				if len(o.requests) != 1 {
					t.Fatalf("%d BatchActionRequestMsg went through Update, want exactly one", len(o.requests))
				}
				req := o.requests[0]
				if req.Verb != v.batch {
					t.Errorf("request verb = %q, want %q", req.Verb, v.batch)
				}
				if !slices.Equal(req.Targets, targetsOf(members)) {
					t.Errorf("request targets = %+v, want the four members with their FULL IDs in list order %+v", req.Targets, targetsOf(members))
				}
				wantJournal(t, fake, journalOnFull(v.argv, members...)...)
				footerIsExactly(t, m, sharedcomponents.LevelInfo, v.past+" 4 of 4")

				// One run of the registry, one item per member, in order.
				run := o.run.reg.Snapshot()[0]
				if run.Kind != jobs.KindLifecycle || len(run.Items) != 4 {
					t.Fatalf("run = %q with %d items, want %q with 4", run.Kind, len(run.Items), jobs.KindLifecycle)
				}
				for i, r := range members {
					if run.Items[i].Target != fullOf(r.ID) || run.Items[i].Name() != r.Name {
						t.Errorf("item %d = %q shown as %q, want %q as %q", i, run.Items[i].Target, run.Items[i].Name(), fullOf(r.ID), r.Name)
					}
				}
			})
		}
	})
}

// The cost and the shape of the argv: ONE grouped read for the four full IDs, never a call per
// container; no short ID, no project name, no `compose`, no option in any lifecycle argv (OC-50).
func TestTheProjectActionReadsTheFullIDsOnceAndBuildsNoComposeArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		fake := installScope(t, shape, verbsOnFull("stop", members...)...)
		o := &scopeOutcome{}

		o.runProject(t, selectNamed(t, scopeModel(t), "api"), scopeProject, 4, "Stop")

		if n := resolveCalls(fake); n != 1 {
			t.Errorf("the full IDs were read %d times, want exactly one `%s`", n, strings.Join(scopeResolveArgv, " "))
		}
		for _, call := range fake.Invocations() {
			if word := composeArgvWord(call.Args); word != "" {
				t.Errorf("the engine was asked %q: the word %q holds compose (guard G9)", call.Args, word)
			}
			for _, w := range call.Args {
				if strings.Contains(w, scopeProject) {
					t.Errorf("the engine was asked %q: the project name is in an argv (guard G9)", call.Args)
				}
			}
		}
		for _, argv := range engineJournal(fake) {
			if len(argv) != 2 || len(argv[1]) != 64 {
				t.Errorf("lifecycle argv %q: want `<verb> <64 hex>`, nothing else (no option, no short ID, no name)", argv)
			}
		}
	})
}

// Rule 110: Update asks the engine nothing, neither to open the modals, nor to pick the scope,
// nor to pick the verb. It is the command it returns that does.
func TestNoEngineCallIsMadeInUpdate(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape, verbsOnFull("stop", shopMembers()...)...)
		m := selectNamed(t, scopeModel(t), "api")
		calls := func(where string) {
			t.Helper()
			if n := len(fake.Invocations()); n != 0 {
				t.Errorf("Update asked the engine %d times by the time of %s: %q", n, where, engineArgv(fake)())
			}
		}

		m, cmd := pressKey(t, m)
		calls("K")
		m = (&scopeOutcome{}).pump(t, m, cmd)
		m, _ = pickInModal(t, m, allLabel(4, scopeProject))
		calls("the pick of the scope")
		_, cmd = pickInModal(t, m, "Stop")
		calls("the pick of the verb")
		if cmd == nil {
			t.Error("the pick of the verb returned no command: nothing would ever run")
		}
	})
}

// ── The list is FROZEN when the scope modal opens ─────────────────────────────────────────

// A container of the project that appears after the preview is not touched, a member whose state
// changed is still a target, and a member the list no longer holds is still a target: the IDs are
// the ones the preview showed, the engine is asked for those and no other.
func TestTheTargetsAreTheOnesFrozenWhenTheModalOpened(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		newcomer := scopeCtr("e6e6e6e6e6e6", "worker", "running", scopeProject)
		// The engine knows the newcomer: a read that listed the project by what it sees now would stop it.
		fake := installScopeWith(t, shape, psFull(append(scopeRows(), newcomer)...), verbsOnFull("stop", members...)...)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))

		// The 2 s refresh arrives while the modal is open: worker joined, api and web changed state,
		// db is no longer listed.
		changed := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "api", "exited", scopeProject),
			scopeCtr("b2b2b2b2b2b2", "cache", "exited", scopeProject),
			scopeCtr("d4d4d4d4d4d4", "web", "created", scopeProject),
			newcomer,
		}
		m = feed(t, m, ContainersListMsg{Containers: append(changed, elsewhere()...)})
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		// And again between the scope and the verb.
		m = feed(t, m, ContainersListMsg{Containers: append([]docker.Container{newcomer}, elsewhere()...)})
		m = o.pickLabel(t, m, "Stop")
		m = o.finish(t, m)

		wantJournal(t, fake, journalOnFull("stop", members...)...)
		if len(o.requests) != 1 || !slices.Equal(o.requests[0].Targets, targetsOf(members)) {
			t.Errorf("request = %+v, want the four frozen members only", o.requests)
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 4 of 4")
	})
}

// A member that the engine no longer has by the time the verb is picked is never asked for by its
// short ID (a container could be NAMED like that short ID: DEVDESK-949): the three others are
// stopped by their full IDs, in order.
func TestAMemberTheEngineLostIsNeverAskedForByItsShortID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		withoutDB := slices.DeleteFunc(slices.Clone(scopeRows()), func(c docker.Container) bool { return c.Name == "db" })
		survivors := slices.DeleteFunc(slices.Clone(members), func(c docker.Container) bool { return c.Name == "db" })
		fake := installScopeWith(t, shape, psFull(withoutDB...), verbsOnFull("stop", survivors...)...)
		o := &scopeOutcome{}

		m := o.runProject(t, selectNamed(t, scopeModel(t), "api"), scopeProject, 4, "Stop")

		wantJournal(t, fake, journalOnFull("stop", survivors...)...)
		for _, argv := range engineJournal(fake) {
			if len(argv) > 1 && len(argv[1]) != 64 {
				t.Errorf("the engine was asked %q: only full IDs may leave", argv)
			}
		}
		if m.batch != nil {
			t.Error("the batch never ended")
		}
	})
}

// QUESTION (the story says: a vanished member is `already gone` through the bilan): the OC-52
// bilan counts a gone container as stopped. How the view hands that result to the batch is the
// coder's to design (BatchActionRequestMsg has no result today); this test pins only what the
// story says the user reads.
func TestAMemberTheEngineLostIsReportedAlreadyGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		withoutDB := slices.DeleteFunc(slices.Clone(scopeRows()), func(c docker.Container) bool { return c.Name == "db" })
		survivors := slices.DeleteFunc(slices.Clone(members), func(c docker.Container) bool { return c.Name == "db" })
		installScopeWith(t, shape, psFull(withoutDB...), verbsOnFull("stop", survivors...)...)
		o := &scopeOutcome{}

		m := o.runProject(t, selectNamed(t, scopeModel(t), "api"), scopeProject, 4, "Stop")

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 4 of 4 — 1 already gone")
	})
}

// ── Criterion 4: a partial failure is OC-52's bilan ────────────────────────────────────────

// One of the four refuses: the other three are processed, the footer is the bilan of OC-52 and
// names the container, and the engine's words are nowhere.
func TestAPartialFailureShowsTheBilanOfTheBatch(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		exchanges := append(verbsOnFull("restart", members[0], members[2], members[3]),
			fakecli.Exchange{Args: []string{"restart", fullOf(members[1].ID)}, Reply: fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"}})
		fake := installScope(t, shape, exchanges...)
		o := &scopeOutcome{}

		m := o.runProject(t, selectNamed(t, scopeModel(t), "web"), scopeProject, 4, "Restart")

		wantJournal(t, fake, journalOnFull("restart", members...)...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Restarted 3 of 4 — 'cache' could not be restarted")
		if strings.Contains(m.footer.Text(), "ENGINE WORDS") {
			t.Error("the engine's words reached the footer")
		}
	})
}

// ── Fail closed: the full IDs could not be read ────────────────────────────────────────────

// When the ID of a frozen member cannot be told (two containers share its 12 first characters), or
// `ps` fails, or it prints what is not a full ID, NOTHING is run: no lifecycle argv, no run, and
// the footer says so at level Warn or Error, in DevDesk's words.
func TestAnUnreadableResolutionStartsNothing(t *testing.T) {
	members := shopMembers()
	twin := fullOf("a1a1a1a1a1a1")[:12] + strings.Repeat("e", 52) // same 12 first characters as api
	tests := []struct {
		name  string
		psOut string
		reply *fakecli.Reply
	}{
		{"two containers share the short ID", psFull(scopeRows()...) + twin + "\n", nil},
		{"ps prints a truncated ID", "a1a1a1a1a1a1\nb2b2b2b2b2b2\nc3c3c3c3c3c3\nd4d4d4d4d4d4\n", nil},
		{"ps prints something that is not an ID", "-f\n", nil},
		{"ps fails", "", &fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				resolve := fakecli.Exchange{Args: scopeResolveArgv, Reply: fakecli.Reply{Stdout: tt.psOut}}
				if tt.reply != nil {
					resolve.Reply = *tt.reply
				}
				fake := installEngine(t, shape, append([]fakecli.Exchange{resolve}, verbsOnFull("stop", members...)...)...)
				o := &scopeOutcome{}
				m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
				if m.choiceModal != nil {
					m = o.pickLabel(t, m, allLabel(4, scopeProject))
				}
				if m.choiceModal != nil {
					m = o.pickLabel(t, m, "Stop")
				}

				wantNoVerb(t, fake)
				if o.run != nil || m.batch != nil {
					t.Error("a run was started although a target could not be told")
				}
				if text := m.footer.Text(); text == "" || strings.Contains(text, "ENGINE WORDS") {
					t.Errorf("footer = %q, want a sentence in DevDesk's words", text)
				}
				if lvl := m.footer.Level(); lvl != sharedcomponents.LevelWarning && lvl != sharedcomponents.LevelError {
					t.Errorf("footer level = %v, want Warn or Error", lvl)
				}
			})
		}
	})
}

// An engine that is not there says the fixed sentence of OC-24 at level Error, and starts nothing.
func TestAnUnavailableEngineSaysItsFixedSentenceAndStartsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, fakecli.Exchange{Args: scopeResolveArgv, Reply: unavailableReply(shape)})
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m = o.pickLabel(t, m, "Stop")

		wantNoVerb(t, fake)
		sentence := (&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: shape.Name}).UserMessage()
		footerIsExactly(t, m, sharedcomponents.LevelError, sentence)
		if o.run != nil || m.batch != nil {
			t.Error("a run was started on an engine that is away")
		}
	})
}

// ── The cap of OC-52 ────────────────────────────────────────────────────────────────────────

// A project of 501 is refused with OC-52's fixed sentence and starts nothing. Where it is refused
// (when K opens, or after the verb) is not pinned: the end result is.
func TestAProjectOfMoreThanFiveHundredIsRefusedWithTheFixedSentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := make([]docker.Container, 0, 501)
		for i := range 501 {
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("c%03d", i), "running", "big"))
		}
		fake := installScopeWith(t, shape, psFull(rows...))
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "c000"))
		if m.choiceModal != nil {
			m = o.pickLabel(t, m, allLabel(501, "big"))
		}
		if m.choiceModal != nil {
			m = o.pickLabel(t, m, "Stop")
		}

		wantNoVerb(t, fake)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, batchTooManyMessage)
		if o.run != nil || m.batch != nil {
			t.Error("a run was started for more than 500 containers")
		}
	})
}

// ── Refusals: a busy row, a lot that runs ──────────────────────────────────────────────────

// K on a row an action is already running on says the usual busy sentence, with no modal, for a
// container of a project as for any other (Rule 130).
func TestKOnABusyProjectContainerSaysBusy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape, verbOK("stop", "a1a1a1a1a1a1"))
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m = o.pickLabel(t, m, thisContainer)
		m, _ = pickInModal(t, m, "Stop") // the Cmd is not run: the row stays busy
		if !m.containerTable.IsBusy("a1a1a1a1a1a1") {
			t.Fatal("setup: the row is not busy")
		}

		m, cmd := pressKey(t, m)
		m = o.pump(t, m, cmd)

		if m.choiceModal != nil {
			t.Errorf("K opened a modal (%q) on a busy row", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, busyMessage)
		wantNoVerb(t, fake)
	})
}

// K while a lot runs says OC-52's busy sentence and opens nothing: one batch at a time.
func TestKWhileALotRunsSaysSoAndOpensNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape, verbsOnFull("stop", shopMembers()...)...)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m = o.pickLabel(t, m, "Stop")
		if o.run == nil || m.batch == nil {
			t.Fatalf("setup: no lot runs; footer = %q", m.footer.Text())
		}

		m = selectNamed(t, m, "web")
		m, cmd := pressKey(t, m)
		m = o.pump(t, m, cmd)

		if m.choiceModal != nil {
			t.Errorf("K opened a modal (%q) while a lot runs", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, batchBusyMessage)
		wantNoVerb(t, fake)
	})
}

// ── esc cancels the lot, and it is announced ────────────────────────────────────────────────

// esc during a project lot cancels it (OC-52): the first target ran, the three others are not
// processed, no argv is built for them.
func TestEscCancelsAProjectLotAfterItsFirstTarget(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := shopMembers()
		fake := installScope(t, shape, verbsOnFull("stop", members[0])...)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m = o.pickLabel(t, m, "Stop")
		m, next := o.run.apply(t, m, nextStep(t, o.run.start.Work("default")))

		m, escCmd := step(t, m, testutil.Key("esc"))
		cancel, ok := testutil.MsgOf[jobs.CancelMsg](escCmd)
		if !ok || cancel.ID != o.run.id {
			t.Fatalf("esc produced %+v (found %v), want jobs.CancelMsg{ID: %d}", cancel, ok, o.run.id)
		}
		o.run.reg.Cancel(cancel.ID)
		m = feed(t, m, jobs.ChangedMsg{Runs: o.run.reg.Snapshot()})
		m, _ = o.run.apply(t, m, nextStep(t, next))

		wantJournal(t, fake, journalOnFull("stop", members[0])...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 1 of 4 — cancelled, 3 not processed")
	})
}
