package docker

import (
	"context"
	"fmt"
	"strings"
)

// fullContainerIDLen is the length of the ID `ps --no-trunc` prints on both engines.
const fullContainerIDLen = 64

// ResolveContainerIDs turns the short IDs (12 hex, as `ps` lists them) a view froze into full
// IDs (64 hex) with ONE `<engine> ps -a -q --no-trunc` and nothing else: no `--filter`, no
// name, no project (OC-53, DEVDESK-868). An action on several containers must not act on a
// short ID: a container can be NAMED like another one's short ID, and the engine resolves a
// name before a prefix (DEVDESK-949).
//
// The map holds short -> full for the containers the engine still has; a short ID it no
// longer holds is absent, without an error (the caller reports the container as gone). A full
// ID maps to itself. Nothing to resolve asks the engine nothing.
//
// It fails closed, with a nil map: an ID that is not lowercase hex of 12 to 64 characters
// (ErrInvalidContainerID, before anything runs), a ctx that is over, an engine that cannot be
// asked (an *UnavailableError), a `ps` that fails or prints a line that is not a full ID, and
// a short ID that two containers share.
func ResolveContainerIDs(ctx context.Context, shortIDs []string) (map[string]string, error) {
	for _, id := range shortIDs {
		if err := requireContainerID("ps", id); err != nil {
			return nil, err
		}
	}
	if len(shortIDs) == 0 {
		return map[string]string{}, nil
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapErr(cmdLabel("ps"), err)
	}
	out, err := runner.Run(dockerCmd{Args: []string{"ps", "-a", "-q", "--no-trunc"}, Ctx: ctx})
	if err != nil {
		return nil, readFailure(cmdLabel("ps"), err)
	}
	full, err := parseFullContainerIDs(out)
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]string, len(shortIDs))
	for _, short := range shortIDs {
		var found string
		for _, id := range full {
			if !strings.HasPrefix(id, short) {
				continue
			}
			if found != "" {
				return nil, fmt.Errorf("%s: %q matches more than one container", cmdLabel("ps"), short)
			}
			found = id
		}
		if found != "" {
			resolved[short] = found
		}
	}
	return resolved, nil
}

// parseFullContainerIDs reads the lines of `ps -a -q --no-trunc`: each one must be a full
// ID, so an engine that ignored --no-trunc, an option or a name fails the read rather than
// being joined by a prefix. A repeated ID is one.
func parseFullContainerIDs(out []byte) ([]string, error) {
	var ids []string
	seen := map[string]bool{}
	for _, line := range splitLines(out) {
		id := strings.TrimSpace(line)
		if len(id) != fullContainerIDLen || !IsContainerID(id) {
			return nil, fmt.Errorf("%s: unreadable output: %q is not a full container ID", cmdLabel("ps"), id)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}
