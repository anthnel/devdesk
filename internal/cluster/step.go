package cluster

// Step is a stage of a creation, in order.
type Step int

const (
	StepPreparingImage Step = iota + 1
	StepStartingControlPlane
	StepInstallingNetwork
	StepWaiting
)

// String is the UI text of the step, "" for an unknown value.
func (s Step) String() string {
	switch s {
	case StepPreparingImage:
		return "Preparing node image"
	case StepStartingControlPlane:
		return "Starting control plane"
	case StepInstallingNetwork:
		return "Installing network"
	case StepWaiting:
		return "Waiting for the cluster"
	}
	return ""
}

// Steps returns every step, in order.
func Steps() []Step {
	return []Step{StepPreparingImage, StepStartingControlPlane, StepInstallingNetwork, StepWaiting}
}
