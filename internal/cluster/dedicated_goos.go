package cluster

import (
	"runtime"
	"strings"
	"testing"
)

// dedicatedGOOS is the platform whose rules for the names in ~/.kube apply. On Windows the file
// system does not tell DEVDESK-DEV.YAML from devdesk-dev.yaml, so ReadDedicatedFiles compares the
// prefix, the suffix and the name without regard to ASCII case there (OC-87c). It is a seam on
// runtime.GOOS so the Linux CI tests the Windows rule.
var dedicatedGOOS = runtime.GOOS

// SwapDedicatedGOOSForTest replaces dedicatedGOOS and returns the previous value. It panics outside
// a test binary.
func SwapDedicatedGOOSForTest(goos string) string {
	if !testing.Testing() {
		panic("cluster: SwapDedicatedGOOSForTest is reserved for tests")
	}
	previous := dedicatedGOOS
	dedicatedGOOS = goos
	return previous
}

const (
	dedicatedPrefix = "devdesk-"
	dedicatedSuffix = ".yaml"
)

// dedicatedBase returns what stands between the prefix and the suffix of the name of a directory
// entry, and whether the entry has the shape of a dedicated kubeconfig. Where names are case
// sensitive the comparison is exact. On Windows it is ASCII-only and the result is lowered, so
// ParseName reads DEVDESK-DEV.YAML as `dev`: every byte of 0x80 or more is refused BEFORE anything
// is folded, because strings.EqualFold folds U+017F (long s) to s and U+212A (Kelvin sign) to k,
// and `devdesk` holds both letters, so a name that merely looks like the dedicated one would be
// taken for it. A per-directory case-sensitive NTFS folder may hold two names this comparison
// confuses; the answer is a display, never a proof.
func dedicatedBase(file string) (string, bool) {
	if dedicatedGOOS != "windows" {
		base, ok := strings.CutPrefix(file, dedicatedPrefix)
		if !ok {
			return "", false
		}
		return strings.CutSuffix(base, dedicatedSuffix)
	}
	for i := range len(file) {
		if file[i] >= 0x80 {
			return "", false
		}
	}
	if len(file) < len(dedicatedPrefix)+len(dedicatedSuffix) ||
		!strings.EqualFold(file[:len(dedicatedPrefix)], dedicatedPrefix) ||
		!strings.EqualFold(file[len(file)-len(dedicatedSuffix):], dedicatedSuffix) {
		return "", false
	}
	return strings.ToLower(file[len(dedicatedPrefix) : len(file)-len(dedicatedSuffix)]), true
}
