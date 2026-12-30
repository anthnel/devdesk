package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), review finding 1 (blocking): the router gives a view the width of its frame,
// borders included, and the viewport takes two cells off for them. A form that paints a line of `width`
// cells, or lets a value fill `width` minus the label, hands the viewport a line two cells too wide: the
// viewport wraps it and the last cells of the value fall on the next row, at column 0 of the frame, under
// the label. The tests read the frame the way the user does (borders off) and fail on a value that is not
// whole on its own lines, hung under the column of the values, and on a button that left the frame.

// Long enough to wrap whatever the terminal: 127 characters of image and 150 of host path.
func longValuesProfile(cfg *config.Config) {
	cfg.Kubernetes.Profiles = []config.ClusterProfile{{
		Name:   strings.Repeat("p", 44),
		Nodes:  []config.ProfileNode{{Role: "control-plane", Image: longImage()}},
		Ports:  []config.ProfilePort{{HostPort: 8080, NodePort: 80, ListenAddress: "0.0.0.0"}},
		Mounts: []config.ProfileMount{{HostPath: longMountHost(), NodePath: "/data"}},
	}}
}

func longImage() string {
	return "registry.example.test/" + strings.Repeat("segment-", 12) + "node:1"
}

func longMountHost() string { return "/srv/" + strings.Repeat("directory-", 15) }

// formArea is what the viewport shows between its borders, one string per row with the two border
// cells removed.
func formArea(t *testing.T, frame string) []string {
	t.Helper()
	lines := strings.Split(frame, "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "┌") && strings.Contains(l, "New cluster") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("no viewport titled New cluster in the frame:\n%s", frame)
	}
	var out []string
	for _, l := range lines[start+1:] {
		if strings.HasPrefix(l, "└") {
			return out
		}
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(l, "│"), "│"))
	}
	t.Fatalf("the viewport has no bottom border:\n%s", frame)
	return nil
}

func nospace(s string) string { return strings.Join(strings.Fields(s), "") }

// blockAfter is the rows after the row that holds title, up to the next blank row.
func blockAfter(t *testing.T, area []string, title string) []string {
	t.Helper()
	for i, l := range area {
		if strings.TrimSpace(l) != title && !strings.Contains(l, title) {
			continue
		}
		var out []string
		for _, next := range area[i+1:] {
			if strings.TrimSpace(next) == "" {
				break
			}
			out = append(out, next)
		}
		return out
	}
	t.Fatalf("no row holds %q:\n%s", title, strings.Join(area, "\n"))
	return nil
}

// summaryValues reads "What will be created" back: label to the value with its continuation rows put
// back. Since DEVDESK-1094 the entries stand under group titles, and the images of the "Images" group have no
// label: they come back under "Images". A continuation row that is not hung under the column of the values
// is a failure of the test.
func summaryValues(t *testing.T, area []string) map[string]string {
	t.Helper()
	titles := map[string]bool{"Cluster": true, "Images": true, "Ports on this machine": true, "Files": true}
	values := map[string]string{}
	group, label, column := "", "", 0
	for _, l := range blockAfter(t, area, "What will be created") {
		indent := len(l) - len(strings.TrimLeft(l, " "))
		if text := strings.TrimSpace(l); indent == 2 && titles[text] {
			group, label = text, ""
			continue
		}
		chevron := " " + theme.IconChevronRight + " "
		if before, after, ok := strings.Cut(l, chevron); ok && (indent == 2 || indent == 4) {
			label = strings.TrimSpace(before)
			column = ansi.StringWidth(before) + ansi.StringWidth(chevron)
			values[label] = after
			continue
		}
		if group == "Images" && indent == 4 {
			values[group] += strings.TrimSpace(l)
			continue
		}
		if label == "" || indent < column {
			t.Errorf("a row of the summary is not hung under the values (indent %d, the values start at cell %d): %q", indent, column, l)
			continue
		}
		values[label] += strings.TrimSpace(l)
	}
	return values
}

func TestTheCreateFormKeepsEveryValueWholeAt80And100Columns(t *testing.T) {
	for _, width := range []int{80, 100} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			b := newCreationBenchAt(t, width, 60) // tall enough for the whole body: no window
			b.let()
			longValuesProfile(b.a.config)
			b.openForm()
			b.p.key("right") // Profile: the one of the user
			area := formArea(t, clustersFrame(b.a))

			for _, l := range area {
				// The only row that may start on the first cell is the field that has the focus.
				if l != "" && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, theme.IconCircleSmall) {
					t.Errorf("a row starts on the first cell of the frame with text that is not a field: %q (a value wrapped by the viewport)", l)
				}
			}

			values := summaryValues(t, area)
			for label, want := range map[string]string{
				"Images":       longImage(),
				"Mounts":       longMountHost() + " → /data",
				"Kubeconfig":   "~/.kube/devdesk-" + strings.Repeat("p", 44) + ".yaml",
				"From profile": "0.0.0.0:8080 → node 80/TCP",
			} {
				if got := nospace(values[label]); got != nospace(want) {
					t.Errorf("%s reads %q on screen, want %q: a value is never shortened and never moved", label, got, nospace(want))
				}
			}

			// A warning hangs under its text, never under the icon or the first cell, and loses no word.
			warnings := blockAfter(t, area, "Warnings (")
			for _, l := range warnings {
				if indent := len(l) - len(strings.TrimLeft(l, " ")); indent < 2 {
					t.Errorf("a row of the warnings starts at cell %d: %q", indent, l)
				}
			}
			flat := nospace(strings.Join(warnings, ""))
			for _, want := range []string{
				"Nodeimage'" + longImage() + "'isnotpinnedbyadigest",
				"Port8080ispublishedon0.0.0.0:othermachinesonthenetworkcanreachit",
			} {
				if !strings.Contains(flat, want) {
					t.Errorf("the warnings do not hold %q:\n%s", want, strings.Join(warnings, "\n"))
				}
			}
		})
	}
}

// The window is computed for the height the router gave: when a value wraps, the extra rows are the form's
// own and counted by windowAt, so the button, the last row of the body, is still the last row of the
// frame when it has the focus.
func TestTheCreateFormKeepsItsButtonInTheFrameAt80And100Columns(t *testing.T) {
	for _, size := range [][2]int{{80, 28}, {100, 28}, {80, 30}, {100, 30}} {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			b := newCreationBenchAt(t, width, height)
			b.let()
			longValuesProfile(b.a.config)
			b.openForm()
			b.p.keys("right", "down", "down", "down", "down", "down") // the long profile, then Workers, Kubernetes, Routing, Name and the button

			frame := clustersFrame(b.a)
			if got := len(strings.Split(frame, "\n")); got != height {
				t.Errorf("the frame has %d rows, want %d", got, height)
			}
			area := formArea(t, frame)
			last := ""
			for _, l := range area {
				if strings.TrimSpace(l) != "" {
					last = l
				}
			}
			if !strings.Contains(last, "Create anyway") {
				t.Errorf("the last row of the form is %q, want the button: it was pushed out of the frame by wrapped rows\n%s", strings.TrimSpace(last), strings.Join(area, "\n"))
			}
			for _, l := range area {
				if l != "" && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, theme.IconCircleSmall) {
					t.Errorf("a row starts on the first cell of the frame with text that is not a field: %q", l)
				}
			}
		})
	}
}
