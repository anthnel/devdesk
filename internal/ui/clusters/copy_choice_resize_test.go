package clusters

import (
	"reflect"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// A window that changes size while the choice is open builds it again (the form of its message depends on the
// height), and the focus stays on the button the user had moved to.
func TestAResizeKeepsTheFocusOfTheChoice(t *testing.T) {
	for _, size := range [][2]int{{80, 12}, {120, 30}} {
		rec := useClipboard(t, nil)
		m, home := openedOn(t, "dev")
		m = feed(t, m, testutil.Resize(100, 20))
		m, _ = press(t, m, "right") // "Use this cluster only"
		m = feed(t, m, testutil.Resize(size[0], size[1]))

		if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Copy" {
			t.Errorf("at %v enter says %q after the resize, want Copy", size, enter.Description)
		}
		answerChoice(t, m, "enter")
		if got, want := rec.Items(), []string{exportOf(home, "dev")}; !reflect.DeepEqual(got, want) {
			t.Errorf("at %v enter after a resize copied %q, want %q: the focus was lost", size, got, want)
		}
	}
}
