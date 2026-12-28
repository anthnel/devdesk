package ociresources

import (
	"log"

	tea "charm.land/bubbletea/v2"
	"github.com/anthnel/devdesk/internal/ui/teaexec"

	"github.com/anthnel/devdesk/internal/docker"
)

// launchRef is the reference Run container hands the engine: the name of a tagged image, the ID
// of an untagged one. The bare repository of an untagged image would make the engine run, and pull,
// `repository:latest`, another image (DEVDESK-1083).
func launchRef(img docker.Image) string {
	return img.ScanTarget()
}

// handleImageExposedPorts opens the launch form once exposed ports are fetched
func (m Model) handleImageExposedPorts(msg ImageExposedPortsMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] exposed ports %s: %v", msg.ImageName, msg.Err)
	}
	// Run container was picked, then N pressed again before the engine answered: the question
	// or the prompt it opened holds the screen, the form does not open under it (OC-49).
	if m.tag != nil {
		return m, nil
	}
	m.launchForm = NewLaunchForm(msg.ImageName, msg.Ports, m.networkTable.Items(), m.width-2)
	m.launchForm.SetHeight(m.height)
	return m, loadLaunchOptionsCmd(msg.ImageName)
}

// handleLaunchOptionsCacheLoaded applies cached options to the launch form if it is still open.
func (m Model) handleLaunchOptionsCacheLoaded(msg LaunchOptionsCacheLoadedMsg) (tea.Model, tea.Cmd) {
	if m.launchForm == nil || msg.Entry == nil || m.launchForm.image != msg.ImageName {
		return m, nil
	}
	m.launchForm.ApplyCached(*msg.Entry)
	// Trigger entrypoint verification if a cached entrypoint is present
	if msg.Entry.Entrypoint != "" {
		m.launchForm.verify = verifyChecking
		m.launchForm.verifySeq++
		return m, verifyEntrypointCmd(m.launchForm.verifySeq, m.launchForm.image, msg.Entry.Entrypoint)
	}
	return m, nil
}

// handleContainerLaunchComplete processes container launch results
func (m Model) handleContainerLaunchComplete(msg ContainerLaunchCompleteMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		// The engine's output can echo an environment value: the log gets its summary.
		// A refusal for a name or a port already taken (OC-26) adds its class, never
		// the value nor a word of the engine.
		refusal := docker.ClassifyLaunch(msg.Err)
		log.Printf("ERROR [oci_resources] launch container: %s%s", docker.LaunchLogText(msg.Err), refusalLogClass(refusal))
		m.lastLaunchOpts = nil
		m.lastLaunchImage = ""
		if text, ok := refusal.UserMessage(); ok {
			return m, m.footer.Error(text)
		}
		return m, m.footer.Error("Failed to launch container — check logs")
	}
	m.footer.Clear()
	if m.lastLaunchOpts != nil {
		saveCmd := saveLaunchOptionsCmd(m.lastLaunchImage, *m.lastLaunchOpts)
		m.lastLaunchOpts = nil
		m.lastLaunchImage = ""
		return m, saveCmd
	}
	return m, nil
}

// refusalLogClass is the class of a classified refusal for the log line.
func refusalLogClass(r docker.LaunchRefusal) string {
	switch r.Reason {
	case docker.LaunchNameTaken:
		return " (refused: name taken)"
	case docker.LaunchPortTaken:
		return " (refused: port taken)"
	}
	return ""
}

// commandCopiedText is the footer notice after ctrl+y: the copied command names
// each environment variable and carries none of its value (OC-16).
const commandCopiedText = "Command copied to clipboard, environment values are not copied"

// handleClipboardCopy processes the result of copying the docker command to clipboard (Rule 128).
func (m Model) handleClipboardCopy(msg ClipboardCopyMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] clipboard copy: %v", msg.Err)
		return m, m.footer.Error("Failed to copy command to clipboard")
	}
	return m, m.footer.Info(commandCopiedText)
}

// handleLaunchFormSubmitWithCache holds the launch for a confirmation when it
// mounts something sensitive of the host (OC-20) or uses the host network
// (OC-21), and starts it otherwise.
func (m Model) handleLaunchFormSubmitWithCache(msg LaunchFormSubmitMsg) (tea.Model, tea.Cmd) {
	if m.isDoubleSubmit() {
		log.Printf("INFO [oci_resources] launch submit ignored: another one is held or already started")
		return m, nil
	}
	if held, ok := m.holdForConfirmation(msg); ok {
		return held, nil
	}
	return m.startLaunch(msg)
}

// isDoubleSubmit reports whether a submit arrives while another one of the same
// form is held behind the modal or already started (every enter builds one message,
// and several can be in flight): it is dropped, so no modal opens over a form that
// is gone and the held launch is never replaced by another. A submit that outlives
// a form closed by esc is not one: nothing was started, so it is held like any other.
func (m Model) isDoubleSubmit() bool {
	return m.mountPending != nil || (m.launchForm == nil && m.lastLaunchOpts != nil)
}

// startLaunch snapshots form state into the pending save fields before
// delegating to handleLaunchFormSubmit.
func (m Model) startLaunch(msg LaunchFormSubmitMsg) (tea.Model, tea.Cmd) {
	if m.launchForm != nil {
		entry := m.launchForm.ToCacheEntry()
		m.lastLaunchOpts = &entry
		m.lastLaunchImage = m.launchForm.image
	}
	m.launchForm = nil
	return m.handleLaunchFormSubmit(msg)
}

// Interactive (-it) containers require a real TTY, so they are handed off via
// tea.ExecProcess instead of the background launchContainerCmd.
func (m Model) handleLaunchFormSubmit(msg LaunchFormSubmitMsg) (tea.Model, tea.Cmd) {
	opts := msg.Opts
	if opts.Interactive && opts.TTY {
		cmd, err := docker.BuildLaunchCmd(opts)
		if err != nil {
			log.Printf("ERROR [oci_resources] build launch cmd: %v", err)
			return m, m.footer.Error("Failed to launch container — check logs")
		}
		return m, teaexec.Process(cmd, func(err error) tea.Msg {
			if err != nil {
				log.Printf("ERROR [oci_resources] interactive container exit: %v", err)
			}
			return ContainerLaunchCompleteMsg{Err: err}
		})
	}
	return m, launchContainerCmd(opts)
}

// handleResourceFormSubmit handles resource form submission (network or volume creation)
func (m Model) handleResourceFormSubmit(msg ResourceFormSubmitMsg) (tea.Model, tea.Cmd) {
	m.resourceForm = nil
	if msg.Kind == resourceFormNetwork {
		return m, createNetworkCmd(msg.Name, msg.Driver)
	}
	return m, createVolumeCmd(msg.Name, msg.Driver)
}
