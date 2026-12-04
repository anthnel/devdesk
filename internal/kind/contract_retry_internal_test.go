package kind

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// A creation on a VM of 2 vCPU fails about once in eight with one signature: kubeadm cannot create the admin
// ClusterRoleBinding because the API server does not answer in time (docs/measurements/2026-11-30-cluster-kind.md,
// section 1), and the first creation after a restoration often does. A contract may try again for that and for
// nothing else: another failure is a finding, not noise.
//
//	const createRetries = 2
//	func isKubeadmTimeout(err error) bool
//	func createRetrying(ctx, create, remove func(context.Context) error, onRetry func(attempt int, err error)) (attempts int, err error)
//
// createRetrying calls create; when its error isKubeadmTimeout and fewer than createRetries retries were made, it
// calls remove (the deletion of the same cluster, so the next attempt starts from nothing: an error of remove
// ends it with that error), reports the attempt through onRetry (1-based number of the attempt that failed, and its
// error) and calls create again. It returns the number of attempts made and the error of the last one. Any other
// error, a context that ended before or between the attempts, ends it at once.

func kubeadmTimeout(t testing.TB) error {
	t.Helper()
	cause := "error: error execution phase wait-control-plane: cannot obtain client without bootstrap: could not bootstrap the admin user in file admin.conf: unable to create ClusterRoleBinding: context deadline exceeded"
	return cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, mustName(t, ruleName(ruleRun, "a")), cause, nil)
}

func TestIsKubeadmTimeoutIsOnlyTheMeasuredSignature(t *testing.T) {
	name := mustName(t, ruleName(ruleRun, "a"))
	waitExpired := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, name, "the wait for the cluster timed out", nil)
	waitExpired.ClusterLeft = true
	leftWithTheSignature := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, name,
		"error: error execution phase wait-control-plane: could not bootstrap the admin user in file admin.conf: unable to create ClusterRoleBinding: context deadline exceeded", nil)
	leftWithTheSignature.ClusterLeft = true
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"the signature", kubeadmTimeout(t), true},
		{"the words of the signature on a cluster that was left: the wait expired, nothing failed", leftWithTheSignature, false},
		{"the signature, wrapped", fmt.Errorf("create: %w", kubeadmTimeout(t)), true},
		{"a control plane that did not come up for another reason", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, name, "error execution phase wait-control-plane: x", nil), false},
		{"the wait that expired: the cluster is there and slow", waitExpired, false},
		{"a timeout with no cause", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, name, "", nil), false},
		{"the words of the signature under another class", cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, name, "wait-control-plane unable to create ClusterRoleBinding", nil), false},
		{"a name taken", cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, name, "x", nil), false},
		{"a port taken", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, name, "x", nil), false},
		{"an image that cannot be pulled", cluster.NewError(cluster.ClassImagePull, cluster.OpCreate, name, "x", nil), false},
		{"an engine that is down", cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, name, "x", nil), false},
		{"an unsafe kubeconfig", cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, name, "x", nil), false},
		{"a cancellation", context.Canceled, false},
		{"a deadline of the caller", context.DeadlineExceeded, false},
		{"an error that is not one of the backend", errors.New("wait-control-plane unable to create ClusterRoleBinding"), false},
		{"no error", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isKubeadmTimeout(tt.err); got != tt.want {
				t.Errorf("isKubeadmTimeout(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// script is a creation that fails as told, one entry per attempt, and a deletion that counts.
type script struct {
	errs      []error
	creates   int
	removes   int
	removeErr error
	retries   []string
}

func (s *script) create(context.Context) error {
	i := s.creates
	s.creates++
	if i >= len(s.errs) {
		return nil
	}
	return s.errs[i]
}

func (s *script) remove(context.Context) error { s.removes++; return s.removeErr }

func (s *script) onRetry(attempt int, err error) {
	s.retries = append(s.retries, fmt.Sprintf("%d:%v", attempt, err != nil))
}

func TestCreateIsRetriedOnlyOnTheKubeadmTimeout(t *testing.T) {
	other := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustName(t, ruleName(ruleRun, "a")), "port", nil)
	tests := []struct {
		name         string
		errs         []error
		wantAttempts int
		wantRemoves  int
		wantErr      bool
	}{
		{"it works at once", nil, 1, 0, false},
		{"one kubeadm timeout, then it works", []error{kubeadmTimeout(t)}, 2, 1, false},
		{"two kubeadm timeouts, then it works", []error{kubeadmTimeout(t), kubeadmTimeout(t)}, 3, 2, false},
		{"three kubeadm timeouts: two retries is all there is", []error{kubeadmTimeout(t), kubeadmTimeout(t), kubeadmTimeout(t), nil}, 3, 2, true},
		{"another failure at once is a finding", []error{other}, 1, 0, true},
		{"a kubeadm timeout, then another failure", []error{kubeadmTimeout(t), other}, 2, 1, true},
		{"a cancellation", []error{context.Canceled}, 1, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &script{errs: tt.errs}

			attempts, err := createRetrying(context.Background(), s.create, s.remove, s.onRetry)

			if attempts != tt.wantAttempts || s.creates != tt.wantAttempts {
				t.Errorf("attempts = %d (creates %d), want %d", attempts, s.creates, tt.wantAttempts)
			}
			if s.removes != tt.wantRemoves {
				t.Errorf("the cluster was deleted %d time(s), want %d: once between two attempts, never after the last", s.removes, tt.wantRemoves)
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, want an error: %v", err, tt.wantErr)
			}
			if len(s.retries) != tt.wantRemoves {
				t.Errorf("onRetry was called %d time(s), want %d: the number of retries is logged", len(s.retries), tt.wantRemoves)
			}
		})
	}
	if createRetries != 2 {
		t.Errorf("createRetries = %d, want 2", createRetries)
	}
}

func TestCreateRetryStopsWhenTheDeletionBetweenTwoAttemptsFails(t *testing.T) {
	s := &script{errs: []error{kubeadmTimeout(t), nil}, removeErr: errors.New("could not delete")}

	attempts, err := createRetrying(context.Background(), s.create, s.remove, s.onRetry)

	if attempts != 1 || err == nil || !strings.Contains(err.Error(), "could not delete") {
		t.Errorf("attempts = %d, error = %v, want one attempt and the error of the deletion: a second creation over a half-deleted cluster is a name taken", attempts, err)
	}
}

func TestCreateRetryDoesNotStartAnAttemptWithAnEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &script{errs: []error{kubeadmTimeout(t), nil}}
	create := func(c context.Context) error { err := s.create(c); cancel(); return err } // the context ends during the first attempt

	attempts, err := createRetrying(ctx, create, s.remove, s.onRetry)

	if attempts != 1 || !errors.Is(err, context.Canceled) {
		t.Errorf("attempts = %d, error = %v, want one attempt and the cancellation: nothing is retried once the contract was stopped", attempts, err)
	}
	if s.removes != 0 {
		t.Errorf("the cluster was deleted %d time(s) by a retry that did not happen", s.removes)
	}
}
