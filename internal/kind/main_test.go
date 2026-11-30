package kind

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// TestMain makes the test binary answer as `kind`, `docker` and `podman` when fakecli.Install
// started it under one of those names (OC-02): the backend starts the tools by name through
// PATH, as it does in production, and every run lands in the journal of the fake.
func TestMain(m *testing.M) { os.Exit(fakecli.Main(m)) }
