// Package kind is the cluster backend that drives the kind binary found on PATH
// (OC-59b, DEVDESK-970): no download, no checksum. It is the only package that names the
// tool; every error it returns is neutral (internal/cluster), and the words of the tool
// reach a log through LogText() only.
//
// This part of the backend reads: Detect and List. Create and Delete are validated and
// then refused until the stories that deliver them.
package kind
