package cluster_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a (DEVDESK-970), step A4: the name budget of a profile (lot 5, point 4; plan E15, E16, E18).
//
// MaxNameLength (49) is the longest name for ONE control plane: <name>-control-plane must fit a
// 63-byte host name. A profile with two control planes gets a load balancer node, whose name
// <name>-external-load-balancer is 23 characters long, so the limit drops to 40 (OC-58 probe,
// section 10). The number is the BACKEND's (it knows its node names), so the package holds no
// constant that supposes the tool:
//
//	type NameLimiter interface{ NameLimit(p Profile) int }
//	func ReasonNameTooLongForProfile(limit int) string // "Name is longer than <limit> characters, the limit for this profile"
//	func CheckNameLimit(b Backend, n Name, p Profile) error
//
// CheckNameLimit is nil for a backend that is no NameLimiter, for a limit that says nothing (<= 0)
// or that is not tighter than MaxNameLength (>= it); else a *NameError for a longer name, built the
// way ParseNewName builds its own (so errors.Is(err, ErrInvalidName) holds and the value is quoted
// cut). Request.Validate does NOT call it (it has no backend); kind.Create does, right after
// Validate, and the form of OC-63a1 calls it at each keystroke: one function, one sentence.

// plainBackend is a Backend that does not limit names. Only NameLimit is ever called on a
// limiter, so the interface is embedded and left nil: any other call panics, which is the point.
type plainBackend struct{ cluster.Backend }

// limitedBackend implements NameLimiter and records what it was asked.
type limitedBackend struct {
	cluster.Backend
	limit int
	asked []cluster.Profile
}

func (l *limitedBackend) NameLimit(p cluster.Profile) int {
	l.asked = append(l.asked, p)
	return l.limit
}

func nameOf(t testing.TB, n int) cluster.Name {
	t.Helper()
	return mustName(t, strings.Repeat("a", n))
}

func TestReasonNameTooLongForProfileIsAFunctionOfTheLimit(t *testing.T) {
	for limit, want := range map[int]string{
		40: "Name is longer than 40 characters, the limit for this profile",
		30: "Name is longer than 30 characters, the limit for this profile",
		1:  "Name is longer than 1 characters, the limit for this profile",
	} {
		if got := cluster.ReasonNameTooLongForProfile(limit); got != want {
			t.Errorf("ReasonNameTooLongForProfile(%d) = %q, want %q", limit, got, want)
		}
	}
	// It says "the limit for this profile", not a word of the tool nor of a node.
	if toolWord.MatchString(cluster.ReasonNameTooLongForProfile(40)) {
		t.Errorf("%q names the tool", cluster.ReasonNameTooLongForProfile(40))
	}
	// The constant of the package says 49 and stays: the form of a profile with one control plane.
	if cluster.ReasonNameTooLong != "Name is longer than 49 characters" {
		t.Errorf("ReasonNameTooLong = %q: the budget of the package is still 49", cluster.ReasonNameTooLong)
	}
}

func TestCheckNameLimit(t *testing.T) {
	profile := cluster.Profile{Name: "p", Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleControlPlane}}}
	t.Run("a backend that is no NameLimiter accepts the longest name", func(t *testing.T) {
		if err := cluster.CheckNameLimit(plainBackend{}, nameOf(t, cluster.MaxNameLength), profile); err != nil {
			t.Errorf("CheckNameLimit = %v, want nil", err)
		}
	})
	t.Run("no backend at all", func(t *testing.T) {
		if err := cluster.CheckNameLimit(nil, nameOf(t, cluster.MaxNameLength), profile); err != nil {
			t.Errorf("CheckNameLimit(nil) = %v, want nil", err)
		}
	})
	t.Run("a limit of 40", func(t *testing.T) {
		b := &limitedBackend{limit: 40}
		for _, n := range []int{1, 39, 40} {
			if err := cluster.CheckNameLimit(b, nameOf(t, n), profile); err != nil {
				t.Errorf("a name of %d characters: CheckNameLimit = %v, want nil", n, err)
			}
		}
		for _, n := range []int{41, 45, cluster.MaxNameLength} {
			err := cluster.CheckNameLimit(b, nameOf(t, n), profile)
			var nerr *cluster.NameError
			if !errors.As(err, &nerr) {
				t.Fatalf("a name of %d characters: CheckNameLimit = %v (%T), want a *NameError", n, err, err)
			}
			if want := cluster.ReasonNameTooLongForProfile(40); nerr.Reason != want {
				t.Errorf("Reason = %q, want %q", nerr.Reason, want)
			}
			if !errors.Is(err, cluster.ErrInvalidName) {
				t.Errorf("errors.Is(err, ErrInvalidName) is false for a name of %d characters", n)
			}
			if got := cluster.UserMessage(err); got != cluster.ReasonNameTooLongForProfile(40) {
				t.Errorf("UserMessage = %q, want the reason", got)
			}
		}
	})
	t.Run("the limiter is asked about the profile of the request", func(t *testing.T) {
		b := &limitedBackend{limit: 40}
		_ = cluster.CheckNameLimit(b, nameOf(t, 41), profile)
		if len(b.asked) != 1 || b.asked[0].Name != "p" || len(b.asked[0].Nodes) != 2 {
			t.Errorf("NameLimit was asked %+v, want once, with the profile given", b.asked)
		}
	})
	t.Run("a limit that says nothing or that is not tighter", func(t *testing.T) {
		for _, limit := range []int{0, -1, -100, cluster.MaxNameLength, cluster.MaxNameLength + 1, 60} {
			if err := cluster.CheckNameLimit(&limitedBackend{limit: limit}, nameOf(t, cluster.MaxNameLength), profile); err != nil {
				t.Errorf("limit %d: CheckNameLimit = %v, want nil (the rule of ParseNewName is the only one)", limit, err)
			}
		}
	})
	t.Run("a limit of 48 refuses 49 and nothing in between is hard-coded", func(t *testing.T) {
		b := &limitedBackend{limit: 48}
		if err := cluster.CheckNameLimit(b, nameOf(t, 48), profile); err != nil {
			t.Errorf("48 characters: %v", err)
		}
		err := cluster.CheckNameLimit(b, nameOf(t, 49), profile)
		var nerr *cluster.NameError
		if !errors.As(err, &nerr) || nerr.Reason != cluster.ReasonNameTooLongForProfile(48) {
			t.Errorf("49 characters: err = %v, want a refusal that quotes the limit of the backend (48)", err)
		}
	})
	t.Run("the zero name is not this function's to judge", func(t *testing.T) {
		if err := cluster.CheckNameLimit(&limitedBackend{limit: 40}, cluster.Name{}, profile); err != nil {
			t.Errorf("CheckNameLimit(zero name) = %v, want nil: ParseNewName says the name is required", err)
		}
	})
}

// Request.Validate has no backend: a 49-character name with two control planes passes it, and only
// CheckNameLimit refuses it.
func TestRequestValidateDoesNotKnowTheBackendBudget(t *testing.T) {
	home := absPath("home", "u")
	name := nameOf(t, cluster.MaxNameLength)
	path, err := cluster.KubeconfigPath(home, name)
	if err != nil {
		t.Fatal(err)
	}
	req := cluster.Request{Name: name, Kubeconfig: path, Profile: cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleControlPlane}}}}
	if err := req.Validate(); err != nil {
		t.Fatalf("Validate = %v, want nil: it knows no backend budget", err)
	}
	if err := cluster.CheckNameLimit(&limitedBackend{limit: 40}, req.Name, req.Profile); err == nil {
		t.Error("CheckNameLimit accepted the name: the budget is the backend's")
	}
}

// ── UserMessage of the refusals of a request (E18) ──────────────────────────

func TestUserMessageOfARefusedNameOrProfileIsItsReason(t *testing.T) {
	t.Run("a name", func(t *testing.T) {
		_, err := cluster.ParseNewName("Dev")
		var nerr *cluster.NameError
		if !errors.As(err, &nerr) {
			t.Fatalf("ParseNewName(Dev) = %v", err)
		}
		if got := cluster.UserMessage(err); got != cluster.ReasonNameStart {
			t.Errorf("UserMessage = %q, want %q", got, cluster.ReasonNameStart)
		}
		if got := cluster.UserMessage(fmt.Errorf("creating: %w", err)); got != cluster.ReasonNameStart {
			t.Errorf("UserMessage(wrapped) = %q, want %q", got, cluster.ReasonNameStart)
		}
		if got := cluster.UserMessage(&cluster.NameError{Reason: "Some fixed reason"}); got != "Some fixed reason" {
			t.Errorf("UserMessage(&NameError{...}) = %q, want its Reason", got)
		}
	})
	t.Run("a profile", func(t *testing.T) {
		reason := cluster.ReasonProfileImage
		err := fmt.Errorf("x: %w", &cluster.ProfileError{Field: "nodes[0].image", Reason: reason})
		if got := cluster.UserMessage(err); got != reason {
			t.Errorf("UserMessage = %q, want %q", got, reason)
		}
		// A profile whose NAME was refused carries the reason of the name, once.
		_, nameErr := cluster.ParseNewName("")
		p := cluster.Profile{Name: ""}
		perr := p.Validate()
		if perr == nil {
			t.Fatal("an unnamed profile validates")
		}
		if got := cluster.UserMessage(perr); got != cluster.ReasonNameEmpty {
			t.Errorf("UserMessage(profile without a name) = %q, want %q (of %v)", got, cluster.ReasonNameEmpty, nameErr)
		}
	})
	t.Run("never the written value", func(t *testing.T) {
		err := cluster.Profile{Name: "ok", Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "-secret-looking-value"}}}.Validate()
		if err == nil {
			t.Fatal("an image that starts with a dash validates")
		}
		if got := cluster.UserMessage(err); strings.Contains(got, "secret-looking") || got == cluster.MsgFailed {
			t.Errorf("UserMessage = %q: want the fixed reason, never the value", got)
		}
	})
	t.Run("a classified error in the chain keeps its own sentence", func(t *testing.T) {
		e := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustName(t, "dev"), "x", nil)
		if got := cluster.UserMessage(fmt.Errorf("w: %w", e)); got != cluster.MsgPortTaken {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgPortTaken)
		}
		if got := cluster.UserMessage(errors.New("plain")); got != cluster.MsgFailed {
			t.Errorf("UserMessage(plain) = %q, want %q", got, cluster.MsgFailed)
		}
	})
}
