package kind

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87h (DEVDESK-987): what the cluster tool prints on native Windows with Docker Desktop is classified
// by the same pure function as on Linux, from the texts measured in the Windows measurement
// (measured_desktop_test.go). The file name avoids the `_windows` suffix on purpose: Go would read it as
// a build constraint, and these tests are valid on every platform.

// classifyAs classifies a text, as stderr of a failed creation of cluster `name` asking for hostPorts.
func classifyAs(t testing.TB, text, name string, hostPorts ...uint16) verdict {
	t.Helper()
	req := requestFor(t, name, []cluster.NodeSpec{controlPlane("")}, hostPorts...)
	return mustClassify(t, req, outcome{Stderr: []byte(text), ExitCode: 1})
}

// The engine that Docker Desktop does not start answers `failed to connect to the docker API at ...`: the
// line is read by its start, in the three places the measurement saw it (alone, after `Command Output: `,
// on the line after the JSON line of `docker info`), and never by its end, which is a message of Windows
// in the language of the system.
func TestWindowsEngineStoppedIsEngineUnavailable(t *testing.T) {
	for _, id := range []string{
		"windows, engine stopped, alone",
		"windows, engine stopped, get clusters",
		"windows, engine stopped, delete",
		"windows, engine stopped, create",
	} {
		t.Run(id, func(t *testing.T) {
			v := classifyAs(t, tableEntry(t, id).Stderr, "ddmeasure-s")
			if v.Class != cluster.ClassEngineUnavailable {
				t.Fatalf("Class = %v (cause %q), want ClassEngineUnavailable", v.Class, v.Cause)
			}
			if !strings.HasPrefix(v.Cause, measuredWindowsEngineStoppedPrefix) {
				t.Errorf("Cause = %q, want the engine's line", v.Cause)
			}
			if strings.Contains(v.Cause, `"ID":""`) || strings.Contains(v.Cause, "filler") || len(v.Cause) > 600 {
				t.Errorf("Cause is %d bytes and holds the JSON line of the engine information", len(v.Cause))
			}
		})
	}

	// The end of the line is another language, or is missing: the class does not depend on it.
	const start = measuredWindowsEngineStoppedPrefix + "npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: "
	for name, end := range map[string]string{
		"English":   "open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.",
		"German":    "open //./pipe/dockerDesktopLinuxEngine: Das System kann die angegebene Datei nicht finden.",
		"cut short": "open //./pipe/dockerDesktopLinuxEngine: ",
		"nothing":   "",
	} {
		t.Run("the end of the line in "+name, func(t *testing.T) {
			text := strings.Replace(tableEntry(t, "windows, engine stopped, get clusters").Stderr, measuredWindowsEngineStopped, start+end, 1)
			if v := classifyAs(t, text, "ddmeasure-s"); v.Class != cluster.ClassEngineUnavailable {
				t.Errorf("Class = %v, want ClassEngineUnavailable", v.Class)
			}
		})
	}

	// What is not the engine's line is not this class: the words in the middle of another line, another
	// spelling of the start, and the words of another call than a connection.
	for name, line := range map[string]string{
		"in the middle of a line":   "something failed to connect to the docker API at npipe:////./pipe/x",
		"another case":              "Failed to connect to the docker API at npipe:////./pipe/x",
		"another sentence":          "failed to connect to the registry at https://registry.example.com",
		"the start of the sentence": "failed to connect to the docker",
	} {
		t.Run("not "+name, func(t *testing.T) {
			text := "ERROR: failed to create cluster: something nobody measured\n\nCommand Output: " + line + "\n"
			if v := classifyAs(t, text, "dev"); v.Class != cluster.ClassUnknown {
				t.Errorf("Class = %v, want ClassUnknown", v.Class)
			}
		})
	}
}

// A client that is not on the PATH of Windows is `executable file not found in %PATH%`, next to the
// `$PATH` of Linux, which stays an engine problem.
func TestPercentPathIsEngineUnavailable(t *testing.T) {
	for _, id := range []string{"windows, client absent, get clusters", "windows, client absent, create"} {
		t.Run(id, func(t *testing.T) {
			v := classifyAs(t, tableEntry(t, id).Stderr, "dev")
			if v.Class != cluster.ClassEngineUnavailable {
				t.Fatalf("Class = %v (cause %q), want ClassEngineUnavailable", v.Class, v.Cause)
			}
			if !strings.Contains(v.Cause, "executable file not found in %PATH%") {
				t.Errorf("Cause = %q, want the exec error", v.Cause)
			}
		})
	}
	t.Run("the engine named by the exec error is podman", func(t *testing.T) {
		// ASSEMBLED: the measured Windows text with the engine word of the Podman provider (Podman on
		// Windows was not measured; the word is the one of the Linux probe).
		text := strings.ReplaceAll(tableEntry(t, "windows, client absent, create").Stderr, `"docker"`, `"podman"`)
		if v := classifyAs(t, text, "dev"); v.Class != cluster.ClassEngineUnavailable {
			t.Errorf("Class = %v, want ClassEngineUnavailable", v.Class)
		}
	})
	t.Run("the Linux form is still an engine problem", func(t *testing.T) {
		text := strings.ReplaceAll(tableEntry(t, "windows, client absent, create").Stderr, "%PATH%", "$PATH")
		if v := classifyAs(t, text, "dev"); v.Class != cluster.ClassEngineUnavailable {
			t.Errorf("Class = %v, want ClassEngineUnavailable", v.Class)
		}
	})
	t.Run("another binary is no engine problem", func(t *testing.T) {
		text := "ERROR: failed to create cluster: exec: \"kubectl\": executable file not found in %PATH%\n"
		if v := classifyAs(t, text, "dev"); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
	t.Run("another variable is no engine problem", func(t *testing.T) {
		text := strings.ReplaceAll(tableEntry(t, "windows, client absent, create").Stderr, "%PATH%", "%PATHEXT%")
		if v := classifyAs(t, text, "dev"); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
}

// The refusal of a port a cluster holds is on the line after the identifier Docker prints on the
// `Command Output:` line (the Windows text of section 1): it is read, and it is the port asked for.
func TestPortAfterTheContainerIDLineIsPortTaken(t *testing.T) {
	entry := tableEntry(t, "windows, port held by a cluster")
	v := classifyAs(t, entry.Stderr, "ddmeasure-b", 18082)
	if v.Class != cluster.ClassPortTaken {
		t.Fatalf("asked for 18082: Class = %v (cause %q), want ClassPortTaken", v.Class, v.Cause)
	}
	if !strings.Contains(v.Cause, "18082") || strings.Contains(v.Cause, "\n") {
		t.Errorf("Cause = %q, want the engine's line with the port", v.Cause)
	}
	for _, other := range [][]uint16{{9999}, {18081}, {63385}, {8082}, {1808}, nil} {
		if v := classifyAs(t, entry.Stderr, "ddmeasure-b", other...); v.Class != cluster.ClassUnknown {
			t.Errorf("asked for %v: Class = %v, want ClassUnknown", other, v.Class)
		}
	}
	t.Run("the line after the identifier without the prefix of the engine is a node's", func(t *testing.T) {
		text := strings.Replace(entry.Stderr, "\ndocker: Error response", "\nError response", 1)
		if got := classifyAs(t, text, "ddmeasure-b", 18082).Class; got != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", got)
		}
	})
}

// A host port held by a Windows process is refused with `ports are not available: exposing port TCP
// <address>:<port> -> `, the end being a message of Windows: the port confirmed is the one after the
// address, never the one after the arrow (0), nor the API port, and the end is never read.
func TestWindowsHeldPortIsPortTaken(t *testing.T) {
	entry := tableEntry(t, "windows, port held by a process")
	v := classifyAs(t, entry.Stderr, "ddmeasure-l", 18081)
	if v.Class != cluster.ClassPortTaken {
		t.Fatalf("asked for 18081: Class = %v (cause %q), want ClassPortTaken", v.Class, v.Cause)
	}
	if !strings.Contains(v.Cause, "exposing port TCP 127.0.0.1:18081") || strings.Contains(v.Cause, "\n") {
		t.Errorf("Cause = %q, want the engine's line", v.Cause)
	}
	if got := classifyAs(t, entry.Stderr, "ddmeasure-l", 9999, 18081, 9998).Class; got != cluster.ClassPortTaken {
		t.Errorf("asked for 9999, 18081 and 9998: Class = %v, want ClassPortTaken", got)
	}
	if v.NodesMayRemain {
		t.Error("NodesMayRemain is set though the tool says `Deleted nodes:`")
	}
	// Another port than the one the engine could not expose is not this failure: another host port, the
	// API port, a prefix or an extension of 18081.
	for _, other := range [][]uint16{{18082}, {63387}, {1808}, {8081}, {1}, nil} {
		if got := classifyAs(t, entry.Stderr, "ddmeasure-l", other...).Class; got == cluster.ClassPortTaken {
			t.Errorf("asked for %v: Class = ClassPortTaken, want another class", other)
		}
	}
	// The class does not depend on the localized end of the line, nor on the address family it names.
	for name, end := range map[string]string{
		"English":   "Only one usage of each socket address (protocol/network address/port) is normally permitted.",
		"cut short": "",
	} {
		t.Run("the end of the line in "+name, func(t *testing.T) {
			text := strings.Replace(entry.Stderr, measuredWindowsPortLocalized, end, 1)
			if got := classifyAs(t, text, "ddmeasure-l", 18081).Class; got != cluster.ClassPortTaken {
				t.Errorf("Class = %v, want ClassPortTaken", got)
			}
		})
	}
	t.Run("the words after an identifier, without the prefix of the engine, are a node's", func(t *testing.T) {
		text := strings.Replace(entry.Stderr, "\ndocker: Error response", "\nError response", 1)
		if got := classifyAs(t, text, "ddmeasure-l", 18081).Class; got != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", got)
		}
	})
	t.Run("the words in the output of a node decide nothing", func(t *testing.T) {
		line := "docker: Error response from daemon: ports are not available: exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081: bind: x"
		text := "ERROR: failed to create cluster: something nobody measured\n\nCommand Output: I1130 12:00:00.000000     123 first line of a node, filler, not measured\n" + line + "\n"
		if got := classifyAs(t, text, "ddmeasure-l", 18081).Class; got != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", got)
		}
	})
}

// The texts of the Linux measurements, those that are assembled (the engine's words on the
// `Command Output:` line) and those that are measured (the words on the line after the identifier), are
// classified as before the Windows markers existed.
func TestTheLinuxAssembledPortTextStillClassifies(t *testing.T) {
	for _, id := range []string{
		"port taken, docker", "port taken, podman, tcp", "port taken, podman, tcp4",
		"port held, docker 29.10.1", "port held, docker 28.5.2", "port held, podman 6.2.1", "port held, podman 5.8.11",
	} {
		t.Run(id, func(t *testing.T) {
			out := classifyEntry(t, id)
			name := "r"
			if strings.HasPrefix(id, "port held") {
				name = "ddprobe-pt-1"
			}
			if v := mustClassify(t, requestFor(t, name, []cluster.NodeSpec{controlPlane("")}, 18081), out); v.Class != cluster.ClassPortTaken {
				t.Errorf("asked for 18081: Class = %v (cause %q), want ClassPortTaken", v.Class, v.Cause)
			}
			for _, other := range [][]uint16{{9999}, {1808}, nil} {
				if v := mustClassify(t, requestFor(t, name, []cluster.NodeSpec{controlPlane("")}, other...), out); v.Class != cluster.ClassUnknown {
					t.Errorf("asked for %v: Class = %v, want ClassUnknown", other, v.Class)
				}
			}
		})
	}
}
