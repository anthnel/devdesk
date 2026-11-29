package docker

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-44 (DEVDESK-855), review follow-up: the creation date of podman's `volume ls` was never
// measured (DEVDESK-963). An engine that refuses the placeholder fails the whole command, so
// ListVolumes asks once more with the three-field template: the volumes are listed, Created
// stays empty.
//
// THE REFUSAL TEXT IS HAND-WRITTEN, NOT RECORDED: it is what a Go template says for a field
// the report has not, with podman's exit code 125.
const refusedDatePlaceholder = "Error: template: :1:44: executing \"\" at <.CreatedAt>: can't evaluate field CreatedAt in type *entities.VolumeListReport\n"

const threeFieldList = "pgdata\tlocal\t/var/lib/containers/storage/volumes/pgdata/_data\n"

func podmanVolumeLS() (withDate, withoutDate string) {
	withDate = engine.ShapeFor(engine.Podman).Templates.VolumeLS
	withoutDate, _ = engine.ShapeFor(engine.Podman).Templates.VolumeLSWithoutDate()
	return withDate, withoutDate
}

func TestListVolumesAsksAgainWithoutTheDateWhenPodmanRefusesIt(t *testing.T) {
	withDate, withoutDate := podmanVolumeLS()
	if withoutDate+"\t{{.CreatedAt}}" != withDate {
		t.Fatalf("the fallback template %q is not the main one %q without its date", withoutDate, withDate)
	}
	useEngine(t, engine.Podman)
	fake := fakecli.Install(t, fakecli.Scenario{
		{Tool: engine.Podman, Args: []string{"volume", "ls", "--format", withDate}, Reply: fakecli.Reply{Stderr: refusedDatePlaceholder, Exit: 125}},
		{Tool: engine.Podman, Args: []string{"volume", "ls", "--format", withoutDate}, Reply: fakecli.Reply{Stdout: threeFieldList}},
	}, engine.Podman)
	useRealRunner(t)

	got, err := ListVolumes()

	if err != nil {
		t.Fatalf("ListVolumes() error = %v", err)
	}
	if want := []Volume{{Name: "pgdata", Driver: "local", Mountpoint: "/var/lib/containers/storage/volumes/pgdata/_data"}}; !slices.Equal(got, want) {
		t.Errorf("ListVolumes() = %+v, want %+v (no date)", got, want)
	}
	var journal [][]string
	for _, call := range fake.Invocations() {
		journal = append(journal, call.Args)
	}
	want := [][]string{{"volume", "ls", "--format", withDate}, {"volume", "ls", "--format", withoutDate}}
	if !slices.EqualFunc(journal, want, slices.Equal) {
		t.Errorf("journal = %q, want %q", journal, want)
	}
}

// An engine that cannot be asked is not asked twice.
func TestListVolumesDoesNotAskAgainWhenThePodmanEngineIsUnavailable(t *testing.T) {
	withDate, _ := podmanVolumeLS()
	useEngine(t, engine.Podman)
	for _, answer := range readAnswers[engine.Podman] {
		t.Run(answer.name, func(t *testing.T) {
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: engine.Podman, Args: []string{"volume", "ls", "--format", withDate}, Reply: fakecli.Reply{Stderr: answer.stderr, Exit: 125}},
			}, engine.Podman)
			useRealRunner(t)

			_, err := ListVolumes()

			var unavailable *UnavailableError
			if !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
				t.Errorf("ListVolumes() = %v, want an *UnavailableError of reason %d", err, answer.want)
			}
			if n := len(fake.Invocations()); n != 1 {
				t.Errorf("the engine was started %d times, want 1", n)
			}
		})
	}
}

// Both calls failing is the failure of the list.
func TestListVolumesReportsAFailureOfBothCalls(t *testing.T) {
	withDate, withoutDate := podmanVolumeLS()
	useEngine(t, engine.Podman)
	fake := fakecli.Install(t, fakecli.Scenario{
		{Tool: engine.Podman, Args: []string{"volume", "ls", "--format", withDate}, Reply: fakecli.Reply{Stderr: refusedDatePlaceholder, Exit: 125}},
		{Tool: engine.Podman, Args: []string{"volume", "ls", "--format", withoutDate}, Reply: fakecli.Reply{Stderr: "Error: the plumbing exploded\n", Exit: 125}},
	}, engine.Podman)
	useRealRunner(t)

	got, err := ListVolumes()

	if err == nil || len(got) != 0 {
		t.Fatalf("ListVolumes() = %+v, %v, want an error and no volume", got, err)
	}
	if !strings.HasPrefix(err.Error(), "podman volume ls failed") {
		t.Errorf("Error() = %q, want it to name podman volume ls", err)
	}
	if n := len(fake.Invocations()); n != 2 {
		t.Errorf("the engine was started %d times, want 2", n)
	}
}

// Docker's template has no date: a failure is not retried with the same argv.
func TestListVolumesOfDockerIsNeverAskedTwice(t *testing.T) {
	template := engine.ShapeFor(engine.Docker).Templates.VolumeLS
	if _, ok := engine.ShapeFor(engine.Docker).Templates.VolumeLSWithoutDate(); ok {
		t.Fatal("docker's volume template has a date column to drop")
	}
	useEngine(t, engine.Docker)
	fake := fakecli.Install(t, fakecli.Scenario{
		{Tool: engine.Docker, Args: []string{"volume", "ls", "--format", template}, Reply: fakecli.Reply{Stderr: "Error: boom\n", Exit: 1}},
	}, engine.Docker)
	useRealRunner(t)

	if _, err := ListVolumes(); err == nil {
		t.Fatal("ListVolumes() of a failing docker returned no error")
	}
	if n := len(fake.Invocations()); n != 1 {
		t.Errorf("the engine was started %d times, want 1", n)
	}
}
