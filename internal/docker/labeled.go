package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// OC-59b1 (DEVDESK-970): the one engine read the cluster backend does. The nodes of a
// cluster are the containers that carry the label of the tool; they are found by that
// label and read from the same grouped inspect OC-25 uses (docs/measurements/
// 2026-11-30-cluster-kind.md, section 4, for Config.Labels and HostConfig.PortBindings:
// probed on docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11, not versioned fixtures).
// The backend never starts the engine itself: this function goes through the runner of
// this package, so the engine guards (G1, G2) and the typed unavailability (OC-24) apply.

// LabelQuery says which containers ListLabeledContainers reads and what it keeps.
type LabelQuery struct {
	// Filter is the label key the engine filters on. It is validated
	// (ErrInvalidLabelKey) and never carries a value.
	Filter string
	// Keep lists the label keys copied into LabeledContainer.Labels; no other label
	// of a container is kept.
	Keep []string
}

// PublishedPort is one host binding of a container, read from HostConfig.PortBindings,
// which the engine reports for a stopped container too (NetworkSettings.Ports does not).
// It is not PortBinding, which is the merged column of the `ps` list.
type PublishedPort struct {
	HostIP        string
	HostPort      uint16
	ContainerPort uint16
	Protocol      string // "tcp", "udp" or "sctp", lowercase
}

// LabeledContainer is one container read by ListLabeledContainers.
type LabeledContainer struct {
	ID           string            // the full ID, as the inspect printed it
	Name         string            // without the leading "/" docker prints
	State        string            // State.Status: "running", "exited", "paused"...
	Labels       map[string]string // only the keys of LabelQuery.Keep the container has
	PortBindings []PublishedPort
}

// ErrInvalidLabelKey is returned for a label key ListLabeledContainers refuses; nothing
// is run then.
var ErrInvalidLabelKey = errors.New("invalid label key")

const maxLabelKeyBytes = 253

// labelKeyPattern is a DNS-like label key with an optional "/name" part: it holds
// neither "=" nor a space, so a key cannot turn the filter into another one, and it
// never starts with "-", so it cannot be read as an option.
var labelKeyPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(/[a-zA-Z0-9._-]+)?$`)

func validLabelKey(key string) bool {
	return len(key) <= maxLabelKeyBytes && labelKeyPattern.MatchString(key)
}

// labeledInspect is one line of the grouped inspect, reduced to what the read keeps.
type labeledInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Status string `json:"Status"`
	} `json:"State"`
	Config struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
	} `json:"HostConfig"`
}

// ListLabeledContainers reads the containers, stopped ones included, that carry the
// label q.Filter, with ONE `<engine> ps -a -q --no-trunc --filter label=<key>` and,
// when it lists something, ONE grouped `<engine> inspect --format {{json .}} <id>...`:
// two calls whatever the number of containers. The filter with no value is measured
// (probe of OC-58, section 9: it lists the nodes of every cluster, which is what the cluster
// tool itself runs), and the label of every entry is still read again: a container whose
// Config.Labels has no value for the key is dropped, whatever the engine did with the filter.
//
// It fails closed, as ListContainerUsageContext does: a malformed key (nothing is run),
// an ID that is not a container ID, an error of either call, an output that is not
// JSON, a Labels that is not an object, a host port that is not a number, an inspect
// that does not answer exactly once for every ID asked, or a ctx that is over (checked
// before each call) is an error and no container. An engine that cannot be asked is an
// *UnavailableError (OC-24).
func ListLabeledContainers(ctx context.Context, q LabelQuery) ([]LabeledContainer, error) {
	if !validLabelKey(q.Filter) {
		return nil, ErrInvalidLabelKey
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapErr(cmdLabel("ps"), err)
	}
	out, err := runner.Run(dockerCmd{Args: []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + q.Filter}, Ctx: ctx})
	if err != nil {
		return nil, readFailure(cmdLabel("ps"), err)
	}
	ids, err := parseContainerIDs(out)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapErr(cmdLabel("inspect"), err)
	}
	out, err = runner.Run(dockerCmd{Args: append([]string{"inspect", "--format", usageTemplate}, ids...), Ctx: ctx})
	if err != nil {
		return nil, readFailure(cmdLabel("inspect"), err)
	}
	return parseLabeledContainers(out, ids, q)
}

// parseLabeledContainers reads one JSON object per line and joins it to the IDs asked by Id,
// never by position. The Id must be exactly an ID that was asked (already validated by
// parseContainerIDs): a longer one, a prefix or anything else fails the read, and the ID that is
// returned is the asked one, never a value of the engine that nobody validated.
func parseLabeledContainers(out []byte, asked []string, q LabelQuery) ([]LabeledContainer, error) {
	answered := make([]bool, len(asked))
	var found []LabeledContainer
	for _, line := range splitLines(out) {
		var in labeledInspect
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			return nil, fmt.Errorf("%s: unreadable output: %w", cmdLabel("inspect"), err)
		}
		i := slices.Index(asked, in.ID)
		if i < 0 || answered[i] {
			// Never quote the Id: it is a value of the engine that was not validated.
			return nil, fmt.Errorf("%s: unexpected answer for a container that was not asked, or asked twice", cmdLabel("inspect"))
		}
		answered[i] = true
		if in.Config.Labels[q.Filter] == "" {
			continue
		}
		ports, err := publishedPorts(in)
		if err != nil {
			return nil, err
		}
		c := LabeledContainer{
			ID: asked[i], Name: strings.TrimPrefix(in.Name, "/"), State: in.State.Status,
			Labels: map[string]string{}, PortBindings: ports,
		}
		for _, key := range q.Keep {
			if value, ok := in.Config.Labels[key]; ok {
				c.Labels[key] = value
			}
		}
		found = append(found, c)
	}
	for i, ok := range answered {
		if !ok {
			return nil, fmt.Errorf("%s: no answer for container %s", cmdLabel("inspect"), asked[i])
		}
	}
	return found, nil
}

// publishedPorts reads HostConfig.PortBindings: keys are "<port>/<protocol>", values the
// host side. A binding with no host port (published at random, not yet bound) is not a
// host port and is left out; a host port that is not a number fails the read.
func publishedPorts(in labeledInspect) ([]PublishedPort, error) {
	var ports []PublishedPort
	for spec, bindings := range in.HostConfig.PortBindings {
		number, protocol, _ := strings.Cut(spec, "/")
		containerPort, err := strconv.ParseUint(number, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("%s: unreadable container port", cmdLabel("inspect"))
		}
		if protocol == "" {
			protocol = "tcp"
		}
		for _, b := range bindings {
			if b.HostPort == "" {
				continue
			}
			hostPort, err := strconv.ParseUint(b.HostPort, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("%s: unreadable host port", cmdLabel("inspect"))
			}
			ports = append(ports, PublishedPort{
				HostIP: b.HostIP, HostPort: uint16(hostPort), ContainerPort: uint16(containerPort),
				Protocol: strings.ToLower(protocol),
			})
		}
	}
	// The map has no order: sort so the same inspect always reads the same.
	slices.SortFunc(ports, func(a, b PublishedPort) int {
		return cmp.Or(
			cmp.Compare(a.ContainerPort, b.ContainerPort), strings.Compare(a.Protocol, b.Protocol),
			cmp.Compare(a.HostPort, b.HostPort), strings.Compare(a.HostIP, b.HostIP),
		)
	})
	return ports, nil
}
