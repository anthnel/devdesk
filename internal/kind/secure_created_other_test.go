//go:build !unix

package kind

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a: where there is no owner to read (kubeconfig_other.go), secureCreated answers a
// classified failure and touches nothing, as every function of the file layer does. This file
// compiles on the platforms the backend is not declared for (GOOS=windows go vet); no CI job runs
// it.
func TestSecureCreatedAnswersUnknownWhereFilesCannotBeChecked(t *testing.T) {
	err := secureCreated(`C:\Users\u\.kube\devdesk-dev.yaml`)
	var classified *cluster.Error
	if !errors.As(err, &classified) || classified.Class != cluster.ClassUnknown {
		t.Errorf("secureCreated = %v, want a *cluster.Error of ClassUnknown", err)
	}
}
