package docker

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// Which operating system the containers of the engine run (the mode of Docker Desktop on Windows).
// The one measured answer is `linux` (Docker Desktop in Linux containers mode, and every Linux
// engine). Every other text of this file is INVENTED, not recorded from a Windows containers mode
// engine: `windows` is the value the engine documents, the rest are shapes the reader must not
// believe.
func osTypeArgv() []string { return []string{"info", "--format", "{{.OSType}}"} }

func TestReadEngineOSReadsTheOSTypeOfDocker(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want EngineOS
	}{
		{"linux, as measured", "linux\n", EngineOSLinux},
		{"windows (invented)", "windows\n", EngineOSWindows},
		{"windows in capitals (invented)", "Windows\r\n", EngineOSWindows},
		{"spaces around it (invented)", "  linux  \n", EngineOSLinux},
		{"empty, an engine that is stopped answers the zero value", "\n", EngineOSUnknown},
		{"nothing at all", "", EngineOSUnknown},
		{"another system (invented)", "freebsd\n", EngineOSOther},
		{"a longer text is not believed (invented)", "windows server\n", EngineOSOther},
		{"two lines are not believed (invented)", "windows\nlinux\n", EngineOSOther},
	}
	useEngine(t, engine.Docker)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := stubStrict(t, reply{argv: osTypeArgv(), out: tt.out})

			got, err := ReadEngineOS(context.Background())

			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("ReadEngineOS(%q) = %v, want %v", tt.out, got, tt.want)
			}
			if len(s.calls) != 1 {
				t.Errorf("%d engine calls, want exactly 1", len(s.calls))
			}
		})
	}
}

// Podman's operating system is never read: no call, unknown.
func TestReadEngineOSNeverAsksPodman(t *testing.T) {
	s := stubStrict(t)
	useEngine(t, engine.Podman)

	got, err := ReadEngineOS(context.Background())

	if err != nil || got != EngineOSUnknown {
		t.Errorf("ReadEngineOS = (%v, %v), want (unknown, nil)", got, err)
	}
	if len(s.calls) != 0 {
		t.Errorf("%d engine calls, want none: %q", len(s.calls), callsOf(s))
	}
}

// An engine that cannot be asked is typed (OC-24), and an ended context asks nothing.
func TestReadEngineOSFailsLikeTheOtherReads(t *testing.T) {
	useEngine(t, engine.Docker)
	t.Run("unavailable engine", func(t *testing.T) {
		for _, p := range probedAnswers {
			if p.engine != engine.Docker || p.want == UnavailabilityUnknown {
				continue
			}
			t.Run(p.String(), func(t *testing.T) {
				stubStrict(t, reply{argv: osTypeArgv(), err: exitWith(p.stderr)})

				got, err := ReadEngineOS(context.Background())

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != p.want {
					t.Fatalf("error = %v, want an *UnavailableError of class %d", err, p.want)
				}
				if got != EngineOSUnknown {
					t.Errorf("ReadEngineOS = %v with an error, want unknown", got)
				}
			})
		}
	})
	t.Run("ended context", func(t *testing.T) {
		s := stubStrict(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := ReadEngineOS(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
		if len(s.calls) != 0 {
			t.Errorf("%d engine calls on an ended context, want none", len(s.calls))
		}
	})
}
