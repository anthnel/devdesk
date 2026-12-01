package app

import (
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestRequestResizeCarriesTheSizeOfTheMomentItIsAsked proves the Cmd reads no
// model state: the size is captured when the Cmd is built, in Update (Rule 110).
func TestRequestResizeCarriesTheSizeOfTheMomentItIsAsked(t *testing.T) {
	a := routerAt(t, &fakeView{title: "x"}, 100, 30)

	cmd := a.requestResize()
	a.resize(120, 40)

	got, ok := cmd().(tea.WindowSizeMsg)
	if !ok {
		t.Fatalf("the Cmd returned %T, want tea.WindowSizeMsg", cmd())
	}
	if got.Width != 100 || got.Height != 30 {
		t.Errorf("size = %dx%d, want the 100x30 of the moment the Cmd was built", got.Width, got.Height)
	}
}

// TestRequestResizeCmdRunsBesideResize runs the Cmd in a goroutine while
// resize writes the size, as the Bubble Tea runtime does; -race fails it if
// the Cmd touches the model.
func TestRequestResizeCmdRunsBesideResize(t *testing.T) {
	a := routerAt(t, &fakeView{title: "x"}, 100, 30)

	var wg sync.WaitGroup
	for range 20 {
		cmd := a.requestResize()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cmd()
		}()
		a.resize(100+1, 30)
		a.resize(100, 30)
	}
	wg.Wait()
}
