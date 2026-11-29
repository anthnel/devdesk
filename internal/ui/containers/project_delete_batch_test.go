package containers

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-54 (DEVDESK-869), criteria 2, 3 and 4: `All N` then `Delete` stops then removes EXACTLY the
// containers the preview showed, by their FULL IDs, through the batch of OC-52 (BatchDelete), never
// forced, never a volume, never `compose`, never the project name in an argv.

// ── Criterion 2: the argv ───────────────────────────────────────────────────────────────────

// All four, then Delete: one BatchActionRequestMsg carries the verb docker.BatchDelete and the four
// members (full IDs, names, in list order); the engine receives `stop <full>` then `rm <full>` for
// each, in that order, nothing else: that is also what a stopped member gets (its `stop` is a no-op
// of the engine, which answers 0). The bilan is OC-52's.
func TestAllThenDeleteStopsThenRemovesTheFourFrozenFullIDsInOrder(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		fake := installDelete(t, shape, deleteExchanges(members...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, delModel(t), "db") // any member opens the same scope

		m = o.runProjectDelete(t, m, scopeProject, 4)

		if len(o.requests) != 1 {
			t.Fatalf("%d BatchActionRequestMsg went through Update, want exactly one", len(o.requests))
		}
		req := o.requests[0]
		if req.Verb != docker.BatchDelete {
			t.Errorf("request verb = %q, want %q", req.Verb, docker.BatchDelete)
		}
		if !slices.Equal(req.Targets, targetsOf(members)) {
			t.Errorf("request targets = %+v, want the four members with their FULL IDs in list order %+v", req.Targets, targetsOf(members))
		}
		wantJournal(t, fake, deleteJournal(members...)...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 4 of 4")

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

// The cost and the shape of the argv: ONE grouped read for the four full IDs; every lifecycle argv
// is `stop <64 hex>` or `rm <64 hex>` and nothing else: no option (so no `-f`, `--force`, `-v`,
// `--volumes`), no volume verb, no `compose`, no short ID, no name, no project (guard G9, F/P).
func TestTheProjectDeleteBuildsOnlyBareStopAndRmOnFullIDs(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, deleteExchanges(delMembers()...)...)
		o := &scopeOutcome{}

		o.runProjectDelete(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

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
			if len(argv) != 2 || (argv[0] != "stop" && argv[0] != "rm") || len(argv[1]) != 64 {
				t.Errorf("lifecycle argv %q: want `stop <64 hex>` or `rm <64 hex>`, nothing else (no option, no volume, no short ID, no name)", argv)
			}
		}
		if got := len(engineJournal(fake)); got != 8 {
			t.Errorf("%d lifecycle calls, want 8 (stop and rm for each of the four members)", got)
		}
	})
}

// Rule 110: Update asks the engine nothing, neither to open the modals, nor to pick the scope, nor
// to pick Delete. It is the command it returns that does.
func TestNoEngineCallIsMadeInUpdateByD(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, deleteExchanges(delMembers()...)...)
		m := selectNamed(t, delModel(t), "api")
		calls := func(where string) {
			t.Helper()
			if n := len(fake.Invocations()); n != 0 {
				t.Errorf("Update asked the engine %d times by the time of %s: %q", n, where, engineArgv(fake)())
			}
		}

		m, cmd := pressDelete(t, m)
		calls("D")
		m = (&scopeOutcome{}).pump(t, m, cmd)
		m, _ = pickInModal(t, m, allLabel(4, scopeProject))
		calls("the pick of the scope")
		_, cmd = pickInModal(t, m, projectDeleteLabel)
		calls("the pick of Delete")
		if cmd == nil {
			t.Error("the pick of Delete returned no command: nothing would ever run")
		}
	})
}

// ── Criterion 3: the list is FROZEN when the scope modal opens ──────────────────────────────

// A container of the project that appears after the preview is not deleted (the engine knows it, and
// its short ID is in `ps`), a member whose state changed is still a target, and a member the list no
// longer holds is still a target: the IDs are the ones the preview showed, the engine is asked for
// those and no other. The answer comes between D and `All`, and between `All` and `Delete`.
func TestAContainerThatAppearedAfterThePreviewIsNeverDeleted(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		newcomer := scopeCtr("e6e6e6e6e6e6", "worker", "running", scopeProject)
		// The engine knows the newcomer: a read that listed the project by what it sees now would delete it.
		fake := installScopeWith(t, shape, psFull(append(delRows(), newcomer)...), deleteExchanges(members...)...)
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))

		// The 2 s refresh arrives while the modal is open: worker joined, api and db changed state,
		// web is no longer listed.
		changed := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "api", "exited", scopeProject),
			scopeCtr("b2b2b2b2b2b2", "cache", "exited", scopeProject),
			scopeCtr("c3c3c3c3c3c3", "db", "created", scopeProject),
			newcomer,
		}
		m = feed(t, m, ContainersListMsg{Containers: append(changed, elsewhere()...)})
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		// And again between the scope and the confirmation.
		m = feed(t, m, ContainersListMsg{Containers: append([]docker.Container{newcomer}, elsewhere()...)})
		m = o.pickLabel(t, m, projectDeleteLabel)
		m = o.finish(t, m)

		wantJournal(t, fake, deleteJournal(members...)...)
		for _, argv := range engineJournal(fake) {
			if len(argv) > 1 && argv[1] == fullOf(newcomer.ID) {
				t.Errorf("the engine was asked %q: a container that appeared after the preview was touched", argv)
			}
		}
		if len(o.requests) != 1 || !slices.Equal(o.requests[0].Targets, targetsOf(members)) {
			t.Errorf("request = %+v, want the four frozen members only", o.requests)
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 4 of 4")
	})
}

// A member the engine no longer has by the time Delete is pressed is never asked for by its short ID
// (a container could be NAMED like that short ID, DEVDESK-949): the three others are stopped and
// removed by their full IDs, in order, and the bilan counts it `already gone` (a deletion is done
// when the container is absent).
func TestAMemberTheEngineLostIsAlreadyGoneAndNeverAskedForByItsShortID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		withoutDB := slices.DeleteFunc(slices.Clone(delRows()), func(c docker.Container) bool { return c.Name == "db" })
		survivors := slices.DeleteFunc(slices.Clone(members), func(c docker.Container) bool { return c.Name == "db" })
		fake := installScopeWith(t, shape, psFull(withoutDB...), deleteExchanges(survivors...)...)
		o := &scopeOutcome{}

		m := o.runProjectDelete(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

		wantJournal(t, fake, deleteJournal(survivors...)...)
		for _, argv := range engineJournal(fake) {
			if len(argv) > 1 && len(argv[1]) != 64 {
				t.Errorf("the engine was asked %q: only full IDs may leave", argv)
			}
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 4 of 4 — 1 already gone")
	})
}

// ── Criterion 4: failures are OC-52's bilan ─────────────────────────────────────────────────

// A member that was running, was stopped, and runs AGAIN before its `rm` (a restart policy): the
// engine refuses the removal in its recorded wording (every configuration), DevDesk does not force
// it, does not retry, does not stop it a second time; the other three are deleted, and the footer
// names it and says why in the fixed words.
func TestAMemberThatRunsAgainIsRefusedByRmAndNeverForced(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recordedRefusals(t, "containers", "rm-running", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				members := delMembers()
				var exchanges []fakecli.Exchange
				for _, r := range members {
					exchanges = append(exchanges, verbOK("stop", fullOf(r.ID)))
					if r.Name == "api" {
						exchanges = append(exchanges, rmRefused(fullOf(r.ID), refusal))
					} else {
						exchanges = append(exchanges, verbOK("rm", fullOf(r.ID)))
					}
				}
				fake := installDelete(t, shape, exchanges...)
				o := &scopeOutcome{}

				m := o.runProjectDelete(t, selectNamed(t, delModel(t), "web"), scopeProject, 4)

				wantJournal(t, fake, deleteJournal(members...)...)
				footerIsExactly(t, m, sharedcomponents.LevelWarning, "Deleted 3 of 4 — 'api' could not be deleted (running)")
			})
		}
	})
}

// One of the four fails in a way nobody explains: the other three are processed, the footer is the
// bilan of OC-52 and names the container, the engine's words are nowhere. When it is the `stop` that
// fails, that member's `rm` is never sent.
func TestAPartialFailureOfAProjectDeleteShowsTheBilanOfTheBatch(t *testing.T) {
	unknown := fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		t.Run("rm fails", func(t *testing.T) {
			var exchanges []fakecli.Exchange
			for _, r := range members {
				exchanges = append(exchanges, verbOK("stop", fullOf(r.ID)))
				if r.Name == "cache" {
					exchanges = append(exchanges, rmRefused(fullOf(r.ID), unknown))
				} else {
					exchanges = append(exchanges, verbOK("rm", fullOf(r.ID)))
				}
			}
			fake := installDelete(t, shape, exchanges...)
			o := &scopeOutcome{}

			m := o.runProjectDelete(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

			wantJournal(t, fake, deleteJournal(members...)...)
			footerIsExactly(t, m, sharedcomponents.LevelWarning, "Deleted 3 of 4 — 'cache' could not be deleted")
			if strings.Contains(m.footer.Text(), "ENGINE WORDS") {
				t.Error("the engine's words reached the footer")
			}
		})
		t.Run("stop fails", func(t *testing.T) {
			var exchanges []fakecli.Exchange
			var want [][]string
			for _, r := range members {
				id := fullOf(r.ID)
				if r.Name == "db" {
					exchanges = append(exchanges, fakecli.Exchange{Args: []string{"stop", id}, Reply: unknown})
					want = append(want, []string{"stop", id})
					continue
				}
				exchanges = append(exchanges, verbOK("stop", id), verbOK("rm", id))
				want = append(want, []string{"stop", id}, []string{"rm", id})
			}
			fake := installDelete(t, shape, exchanges...)
			o := &scopeOutcome{}

			m := o.runProjectDelete(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

			wantJournal(t, fake, want...)
			footerIsExactly(t, m, sharedcomponents.LevelWarning, "Deleted 3 of 4 — 'db' could not be deleted")
			if strings.Contains(m.footer.Text(), "ENGINE WORDS") {
				t.Error("the engine's words reached the footer")
			}
		})
	})
}

// ── Fail closed: the full IDs could not be read ─────────────────────────────────────────────

// When the ID of a frozen member cannot be told (two containers share its 12 first characters), or
// `ps` fails, or it prints what is not a full ID, NOTHING is run: no `stop`, no `rm`, no run, and the
// footer says so at level Warn or Error, in DevDesk's words.
func TestAnUnreadableResolutionDeletesNothing(t *testing.T) {
	members := delMembers()
	twin := fullOf("a1a1a1a1a1a1")[:12] + strings.Repeat("e", 52) // same 12 first characters as api
	tests := []struct {
		name  string
		psOut string
		reply *fakecli.Reply
	}{
		{"two containers share the short ID", psFull(delRows()...) + twin + "\n", nil},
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
				fake := installEngine(t, shape, append([]fakecli.Exchange{resolve}, deleteExchanges(members...)...)...)
				o := &scopeOutcome{}
				m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))
				if m.choiceModal != nil {
					m = o.pickLabel(t, m, allLabel(4, scopeProject))
				}
				if m.choiceModal != nil {
					m = o.pickLabel(t, m, projectDeleteLabel)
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

// An engine that is not there says the fixed sentence of OC-24 at level Error, and deletes nothing.
func TestAnUnavailableEngineSaysItsFixedSentenceAndDeletesNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, fakecli.Exchange{Args: scopeResolveArgv, Reply: unavailableReply(shape)})
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m = o.pickLabel(t, m, projectDeleteLabel)

		wantNoVerb(t, fake)
		sentence := (&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: shape.Name}).UserMessage()
		footerIsExactly(t, m, sharedcomponents.LevelError, sentence)
		if o.run != nil || m.batch != nil {
			t.Error("a run was started on an engine that is away")
		}
	})
}

// An engine that goes away DURING the lot ends it with its fixed sentence: the first `stop` is
// refused as unreachable, nothing else is sent (no `rm`, no other member), the rest is not processed.
func TestAnEngineThatGoesAwayDuringTheDeleteEndsTheLot(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		first := fullOf(members[0].ID)
		fake := installDelete(t, shape, fakecli.Exchange{Args: []string{"stop", first}, Reply: unavailableReply(shape)})
		o := &scopeOutcome{}

		m := o.runProjectDelete(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

		wantJournal(t, fake, []string{"stop", first})
		sentence := (&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: shape.Name}).UserMessage()
		if got := m.footer.Text(); !strings.Contains(got, sentence) || !strings.Contains(got, "3 not processed") {
			t.Errorf("footer = %q, want the fixed sentence %q and `3 not processed`", got, sentence)
		}
	})
}

// ── esc ─────────────────────────────────────────────────────────────────────────────────────

// esc during a project delete cancels the lot (OC-52): the first member was stopped AND removed (a
// target is never left stopped and reported not processed), the three others are not processed, no
// argv is built for them.
func TestEscCancelsAProjectDeleteAfterItsFirstTarget(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := delMembers()
		fake := installDelete(t, shape, deleteExchanges(members[0])...)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)
		m = o.pickLabel(t, m, projectDeleteLabel)
		if o.run == nil {
			t.Fatalf("setup: no run started; footer = %q", m.footer.Text())
		}
		m, next := o.run.apply(t, m, nextStep(t, o.run.start.Work("default")))

		m, escCmd := step(t, m, testutil.Key("esc"))
		cancel, ok := testutil.MsgOf[jobs.CancelMsg](escCmd)
		if !ok || cancel.ID != o.run.id {
			t.Fatalf("esc produced %+v (found %v), want jobs.CancelMsg{ID: %d}", cancel, ok, o.run.id)
		}
		o.run.reg.Cancel(cancel.ID)
		m = feed(t, m, jobs.ChangedMsg{Runs: o.run.reg.Snapshot()})
		m, _ = o.run.apply(t, m, nextStep(t, next))

		wantJournal(t, fake, deleteJournal(members[0])...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Deleted 1 of 4 — cancelled, 3 not processed")
	})
}

// esc while the full IDs are read: nothing is deleted, whatever answer arrives afterwards. The `ps`
// did go out (it was in flight); no `stop` and no `rm` follows.
func TestEscDuringTheReadOfADeleteRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, deleteExchanges(delMembers()...)...)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)
		m, cmd := pickInModal(t, m, projectDeleteLabel)
		if m.reading == nil {
			t.Fatal("setup: no read is under way")
		}
		answers := testutil.Msgs(cmd)

		m, escCmd := step(t, m, testutil.Key("esc"))
		m = o.pump(t, m, escCmd)
		for _, a := range answers {
			m = o.pump(t, m, func() tea.Msg { return a })
		}

		if resolveCalls(fake) != 1 {
			t.Errorf("the IDs were read %d times, want the one that was in flight", resolveCalls(fake))
		}
		wantNoVerb(t, fake)
		if o.run != nil || m.batch != nil || len(o.requests) != 0 || m.reading != nil {
			t.Error("a lot started, or the read is still awaited, after esc")
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, projectReadCancelled)
	})
}
