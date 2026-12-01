package components

import (
	tea "charm.land/bubbletea/v2"
)

// TODO(OC-65b, B1): compile stub. The behavior is specified by typed_confirm_modal_test.go and by the plan
// .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md (8.0.3 to 8.0.5, B1). Every test of this component is
// red until the real implementation replaces this file.

// TypedParagraph is one paragraph of the body of a TypedConfirmModal. Short, when set, replaces Text once the
// height is short (step 3 of the reduction).
type TypedParagraph struct {
	Text  string
	Short string
}

// TypedConfirm is what a confirmation that asks for a word typed again says. It names no domain: the caller
// writes every sentence that does.
type TypedConfirm struct {
	Title      string           // the question, holding the expected word; wrapped, never cut
	Body       []TypedParagraph // in reading order
	FieldLabel string           // "Cluster name"; the state line says "the cluster name"
	Expected   string           // compared byte for byte with what is typed; "" never matches
	Action     string           // the label of the action button
	ActionNote string           // the state line while the action button has the focus
	CancelNote string           // the state line while Cancel has the focus
}

// TypedConfirmFocus is the stop that has the focus.
type TypedConfirmFocus int

const (
	TypedFocusField TypedConfirmFocus = iota
	TypedFocusAction
	TypedFocusCancel
)

// TypedConfirmModal is a centered confirmation that asks for a word typed again.
type TypedConfirmModal struct {
	c TypedConfirm
}

// TypedConfirmModalYesMsg is sent by enter on the action button, only when the typed text matches.
type TypedConfirmModalYesMsg struct{ Typed string }

// TypedConfirmModalNoMsg is sent by esc from any stop and by enter on Cancel.
type TypedConfirmModalNoMsg struct{}

// NewTypedConfirmModal builds the modal with the focus in the field.
func NewTypedConfirmModal(c TypedConfirm) *TypedConfirmModal { return &TypedConfirmModal{c: c} }

// SetSize gives the zone the modal is placed in.
func (m *TypedConfirmModal) SetSize(width, height int) {}

// Update handles keys, pastes and the blink of the input.
func (m *TypedConfirmModal) Update(msg tea.Msg) (*TypedConfirmModal, tea.Cmd) { return m, nil }

// View renders the modal.
func (m *TypedConfirmModal) View() string { return "" }

// Matches reports whether what is typed equals Expected, which is not empty.
func (m *TypedConfirmModal) Matches() bool { return false }

// Typed is what the field holds.
func (m *TypedConfirmModal) Typed() string { return "" }

// Focus is the stop that has the focus.
func (m *TypedConfirmModal) Focus() TypedConfirmFocus { return TypedFocusField }

// StateText is the state line without styling.
func (m *TypedConfirmModal) StateText() string { return "" }
