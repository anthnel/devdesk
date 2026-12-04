package kind

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87c (DEVDESK-983): what a failed Windows file call becomes. The reader hands the Win32 error
// code and nothing else (a *PathError of Windows holds the path, so the home and the name of the
// user; a localized message is no log either), and the pure classification decides:
//
//   - ERROR_SHARING_VIOLATION (32, measured in OC-87a section 7 on a delete of a file held open
//     without sharing delete) is cluster.ClassKubeconfigInUse. The caller sets the operation with
//     withOperation, and the sentence depends on it: a deletion has already removed the cluster
//     (the tool ran first), a creation refuses before the tool starts and created nothing;
//   - ERROR_ACCESS_DENIED (5) and ERROR_DELETE_PENDING (303) are ClassUnknown, never a success;
//   - any other code, as GetSecurityInfo or an open can fail with, is ClassUnknown;
//   - ERROR_FILE_NOT_FOUND (2) and ERROR_PATH_NOT_FOUND (3) are not failures but "absent"
//     (isAbsentWinError), which the caller treats like the unix ErrNotExist.
//
// Fail closed: a state that was read but not proven is ClassKubeconfigUnsafe (unsafeFile) and the
// tool is not started, as on unix.

func TestClassifyWinFileError(t *testing.T) {
	dev := mustName(t, "dev")
	cases := []struct {
		name string
		code uint32
		want cluster.Class
	}{
		{"a sharing violation", errorSharingViolation, cluster.ClassKubeconfigInUse},
		{"access denied", errorAccessDenied, cluster.ClassUnknown},
		{"delete pending (the name is still reserved)", errorDeletePending, cluster.ClassUnknown},
		{"the answer of GetSecurityInfo on a handle without READ_CONTROL (1314)", 1314, cluster.ClassUnknown},
		{"a code nobody knows", 4242, cluster.ClassUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyWinFileError(tc.code)
			var classified *cluster.Error
			if !errors.As(err, &classified) {
				t.Fatalf("classifyWinFileError(%d) = %v (%T), want a *cluster.Error: a failed file call is never a success and never a bare error", tc.code, err, err)
			}
			if classified.Class != tc.want {
				t.Errorf("class = %v, want %v", classified.Class, tc.want)
			}
			// The log holds the code and nothing of the machine.
			if log := classified.LogText(); !strings.Contains(log, strconv.FormatUint(uint64(tc.code), 10)) {
				t.Errorf("LogText() = %q, want the code %d", log, tc.code)
			}
			for _, op := range []cluster.Operation{cluster.OpCreate, cluster.OpDelete} {
				err := withOperation(classifyWinFileError(tc.code), op, dev)
				assertNeutral(t, err)
				for what, text := range map[string]string{"Error()": err.Error(), "UserMessage()": cluster.UserMessage(err), "LogText()": cluster.LogText(err)} {
					for _, leak := range []string{`\`, "S-1-", "Users"} {
						if strings.Contains(text, leak) {
							t.Errorf("%s of %v = %q holds %q", what, op, text, leak)
						}
					}
				}
			}
		})
	}
}

// The same sharing violation reads differently per operation: a deletion says the cluster is
// gone and the file stays, a creation says nothing was created. The creation refuses in
// prepareDedicated, which removes a residue before the tool is started, so the tool never runs.
func TestASharingViolationSaysWhatTheOperationDid(t *testing.T) {
	dev := mustName(t, "dev")
	del := withOperation(classifyWinFileError(errorSharingViolation), cluster.OpDelete, dev)
	create := withOperation(classifyWinFileError(errorSharingViolation), cluster.OpCreate, dev)

	if !errors.Is(del, cluster.ErrKubeconfigInUse) || !errors.Is(create, cluster.ErrKubeconfigInUse) {
		t.Fatalf("errors.Is(ErrKubeconfigInUse): delete %v, create %v, want both", errors.Is(del, cluster.ErrKubeconfigInUse), errors.Is(create, cluster.ErrKubeconfigInUse))
	}
	if got := cluster.UserMessage(del); got != cluster.MsgKubeconfigInUseDelete {
		t.Errorf("deletion sentence = %q, want %q", got, cluster.MsgKubeconfigInUseDelete)
	}
	if got := cluster.UserMessage(create); got != cluster.MsgKubeconfigInUseCreate {
		t.Errorf("creation sentence = %q, want %q", got, cluster.MsgKubeconfigInUseCreate)
	}
	if cluster.UserMessage(del) == cluster.UserMessage(create) {
		t.Error("a deletion and a creation say the same sentence: one of them is false")
	}
}

func TestAbsentWinErrors(t *testing.T) {
	for _, tc := range []struct {
		code uint32
		want bool
	}{
		{errorFileNotFound, true},
		{errorPathNotFound, true},
		{errorAccessDenied, false},
		{errorSharingViolation, false},
		{errorDeletePending, false},
		{0, false},
	} {
		if got := isAbsentWinError(tc.code); got != tc.want {
			t.Errorf("isAbsentWinError(%d) = %v, want %v", tc.code, got, tc.want)
		}
	}
}
