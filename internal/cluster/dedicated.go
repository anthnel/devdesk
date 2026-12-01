package cluster

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ResidueMaxBytes is the largest dedicated kubeconfig taken for the residue of a deletion: the
// tool keeps a 28-byte file after it deletes a cluster, and a kubeconfig that holds credentials is
// far larger (OC-58). It is a rule of DevDesk, shared by the backend and the creation form.
const ResidueMaxBytes = 64

// DedicatedFile says what a dedicated kubeconfig is, judged by its directory entry alone.
type DedicatedFile int

const (
	// DedicatedResidue is a regular file of at most ResidueMaxBytes: a creation replaces it.
	DedicatedResidue DedicatedFile = iota + 1
	// DedicatedHeld is a larger regular file: it may hold credentials.
	DedicatedHeld
	// DedicatedOther is anything that is not a regular file (a link, a directory, a FIFO...).
	DedicatedOther
)

// maxDedicatedEntries bounds the entries of ~/.kube one read looks at.
const maxDedicatedEntries = 1000

// ReadDedicatedFiles lists <home>/.kube by name and looks at each devdesk-<name>.yaml (a name
// ParseName accepts) with the lstat of its directory entry: it never opens a file, so a FIFO does
// not block and a file the user cannot read is still judged (OC-66 criterion 4). The key of the
// result is the name. A missing ~/.kube is an empty map; a ~/.kube that is not a directory (nor a link
// to one) is judged by its lstat and never opened; a directory that cannot be read is an
// error, since not knowing is not knowing it is empty; a home that is not absolute is an error
// with no I/O. At most maxDedicatedEntries entries are looked at. It does I/O: call it from a
// Cmd only.
func ReadDedicatedFiles(home string) (map[string]DedicatedFile, error) {
	if !filepath.IsAbs(home) {
		return nil, errors.New("the home directory is not absolute")
	}
	kube := filepath.Join(home, ".kube")
	// The directory is judged by its lstat before anything opens it: an open of a FIFO with no writer
	// blocks for ever. Only a directory, or a link that resolves to one, is read.
	info, err := os.Lstat(kube)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]DedicatedFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if info, err = os.Stat(kube); err != nil {
			return nil, err
		}
	}
	if !info.IsDir() {
		return nil, errors.New("the kube directory is not a directory")
	}
	dir, err := os.Open(kube) // a directory: Open reads names, never a kubeconfig
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()

	entries, err := dir.ReadDir(maxDedicatedEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	found := map[string]DedicatedFile{}
	for _, entry := range entries {
		base, ok := strings.CutPrefix(entry.Name(), "devdesk-")
		if !ok {
			continue
		}
		base, ok = strings.CutSuffix(base, ".yaml")
		if !ok {
			continue
		}
		name, err := ParseName(base)
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue // gone since the listing
		}
		switch {
		case !info.Mode().IsRegular():
			found[name.String()] = DedicatedOther
		case info.Size() > ResidueMaxBytes:
			found[name.String()] = DedicatedHeld
		default:
			found[name.String()] = DedicatedResidue
		}
	}
	return found, nil
}
