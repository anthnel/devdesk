package cluster

import (
	"errors"
	"io/fs"
	"os"
)

// Origin says who created a listed cluster, as far as the presence of its dedicated kubeconfig
// tells. It is a display, never a proof: anyone can create a file of that name, so no decision of
// security (a deletion, a copy) may rest on it.
type Origin int

const (
	// OriginUnknown is the zero value: the dedicated file could not be looked at.
	OriginUnknown Origin = iota
	// OriginDevDesk means the dedicated kubeconfig is a regular file.
	OriginDevDesk
	// OriginOther means there is no dedicated kubeconfig, or the name is one DevDesk would not create.
	OriginOther
)

// String is the text of the Origin cell: "DevDesk", "other", and "" for OriginUnknown.
func (o Origin) String() string {
	switch o {
	case OriginDevDesk:
		return "DevDesk"
	case OriginOther:
		return "other"
	default:
		return ""
	}
}

// ReadOrigin looks at <home>/.kube/devdesk-<ref>.yaml with os.Lstat and never opens it: what a
// kubeconfig holds is a secret DevDesk does not read. It returns the origin and the dedicated
// path ("" when ref is zero or home is not absolute). A zero ref is OriginOther with no I/O and a
// home that is not absolute is OriginUnknown with no I/O. A regular file is OriginDevDesk; a
// missing file, a link, a directory or a FIFO is OriginOther; any other error is OriginUnknown,
// since not knowing is not knowing it is a no. It does I/O: call it from a Cmd only.
func ReadOrigin(home string, ref Name) (Origin, string) {
	if ref.IsZero() {
		return OriginOther, ""
	}
	path, err := KubeconfigPath(home, ref)
	if err != nil {
		return OriginUnknown, ""
	}
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode().IsRegular():
		return OriginDevDesk, path
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return OriginOther, path
	default:
		return OriginUnknown, path
	}
}
