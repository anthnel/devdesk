package kind

// The argv of every invocation of the tool is built here, one []string literal per
// function, every word spelled: a reader (and guard G4, when it lands) sees the whole
// command line in one place.

// versionArgv is `version`.
func versionArgv() []string { return []string{"version"} }

// getClustersArgv is `get clusters`: the names of the clusters, one per line.
func getClustersArgv() []string { return []string{"get", "clusters"} }
