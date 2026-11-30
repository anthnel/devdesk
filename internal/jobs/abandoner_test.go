package jobs

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Review of 63a1, A (decision validated): a message whose next step holds a resource (the cluster
// lane) may be abandoned. The router runs Next() only for a run it found and advanced; for a run that
// was cancelled in the meantime it calls Abandon() instead, which gives the resource back and does not
// block (it runs in Update).
//
// Needs: type Abandoner interface{ Abandon() } in internal/jobs/message.go.

type canBeAbandoned struct{ gone *int }

func (m canBeAbandoned) Transition() Transition { return Transition{Kind: KindProvision} }
func (m canBeAbandoned) Next() tea.Cmd          { return nil }
func (m canBeAbandoned) Abandon()               { *m.gone++ }

var (
	_ Continuer = canBeAbandoned{}
	_ Abandoner = canBeAbandoned{}
)

func TestAbandonerIsAnInterfaceOfItsOwn(t *testing.T) {
	gone := 0
	var msg tea.Msg = canBeAbandoned{gone: &gone}
	a, ok := msg.(Abandoner)
	if !ok {
		t.Fatal("the test message is not an Abandoner")
	}
	a.Abandon()
	if gone != 1 {
		t.Errorf("Abandon ran %d times, want once", gone)
	}
	// A Continuer alone is not an Abandoner: the router does not call what is not there.
	var plain tea.Msg = struct{ Continuer }{canBeAbandoned{gone: &gone}}
	if _, ok := plain.(Abandoner); ok {
		t.Error("a Continuer alone satisfies Abandoner")
	}
}
