package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// runPull is `:pull <image>` (OC-48, DEVDESK-859). The line closes like `:context`'s, and the
// reference is judged by imagepull.ValidateReference before anything is built: a refusal says
// why in the footer (level Error, the fixed sentence of the rule, never the value) and starts
// nothing, not even the OCI view. No argument is an empty reference, and several are refused as a
// space, since a reference holds none.
//
// A valid reference reaches the OCI view as the request an agent's image_pull_start already is,
// with no invocation, so the pull is the verified one (imagepull.Pull), a run in `:jobs` that
// `K` can stop. The user stays where they are, as for the scan of OC-46. The router refuses
// a reference already being pulled itself, because the view's own Warning would be off screen.
func (a *App) runPull(args []string) (tea.Model, tea.Cmd) {
	a.closeCommandLineQuiet()
	ref := strings.Join(args, " ")
	if err := imagepull.ValidateReference(ref); err != nil {
		return a, components.PostFooter(components.LevelError, err.Error())
	}
	if a.pullInFlight(ref) {
		return a, components.PostFooter(components.LevelWarning, ociresources.PullInProgressText)
	}
	a.createView(command.ViewOCIResources)
	return a.routeToView(command.ViewOCIResources, ociresources.ImagePullRequestedMsg{Image: ref})
}

// pullInFlight reports whether the registry holds an unfinished pull of ref.
func (a *App) pullInFlight(ref string) bool {
	for _, run := range jobs.Unfinished(a.jobs.Snapshot()) {
		if run.Kind != jobs.KindPull {
			continue
		}
		for _, item := range run.Items {
			if item.Target == ref && !item.State.Terminal() {
				return true
			}
		}
	}
	return false
}

// routePullComplete delivers the end of a pull to the OCI view, which writes it in its
// footer, and says it where the user is when that view is not on screen: a pull started by
// `:pull` finishes while the user is elsewhere, and its result (pulled, refused by the signature
// check, engine missing) would otherwise go unseen. It is told only when the footer of the
// view changed because of this message, so an older message is never repeated.
func (a *App) routePullComplete(msg ociresources.RegistryPullCompleteMsg) (tea.Model, tea.Cmd) {
	before, _, _ := a.ociFooterNotice()
	_, cmd := a.routeWork(command.ViewOCIResources, msg)
	if a.currentView == command.ViewOCIResources {
		return a, cmd
	}
	after, level, text := a.ociFooterNotice()
	if after == before || text == "" {
		return a, cmd
	}
	return a, tea.Batch(cmd, components.PostFooter(level, components.Printable(text)))
}

// ociFooterNotice reads the footer message of the OCI view, zero when it is not built.
func (a *App) ociFooterNotice() (uint64, components.Level, string) {
	if oci, ok := a.views[command.ViewOCIResources].(ociresources.Model); ok {
		return oci.FooterNotice()
	}
	return 0, components.LevelInfo, ""
}
