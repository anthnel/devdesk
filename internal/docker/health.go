package docker

import "strings"

// Health is the state of a container's healthcheck as the engine's Status text
// states it. The zero value says nothing: no healthcheck, a container that is
// not up, or a wording this build does not know.
type Health int

const (
	// HealthNone is no healthcheck, or none that the text states.
	HealthNone Health = iota
	// HealthHealthy is "(healthy)".
	HealthHealthy
	// HealthStarting is "(health: starting)" on Docker and "(starting)" on Podman.
	HealthStarting
	// HealthUnhealthy is "(unhealthy)".
	HealthUnhealthy
)

// String is the word a view shows: healthy, starting or unhealthy, and "" for
// HealthNone and for any other value.
func (h Health) String() string {
	switch h {
	case HealthHealthy:
		return "healthy"
	case HealthStarting:
		return "starting"
	case HealthUnhealthy:
		return "unhealthy"
	}
	return ""
}

// ParseHealth reads the healthcheck state out of a Status column. It never
// fails: a wording it does not know is HealthNone.
//
// The rule is narrow on purpose. The text must start with "Up " (a container
// that is not up has no health, and Podman keeps the suffix of a stopped one),
// end with a parenthesized group opened after a space, and that last group must
// be exactly one of the known words, in that case. Nothing of the engine's
// text is kept.
func ParseHealth(status string) Health {
	s := strings.TrimSpace(status)
	if !strings.HasPrefix(s, "Up ") || !strings.HasSuffix(s, ")") {
		return HealthNone
	}
	i := strings.LastIndex(s, "(")
	if i < 3 || s[i-1] != ' ' {
		return HealthNone
	}
	switch s[i+1 : len(s)-1] {
	case "healthy":
		return HealthHealthy
	case "starting", "health: starting":
		return HealthStarting
	case "unhealthy":
		return HealthUnhealthy
	}
	return HealthNone
}
