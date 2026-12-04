//go:build !unix && !windows

package kind

// createPrivateDir does nothing here: the file layer is not offered on this platform.
func createPrivateDir(string) error { return errUnsupportedFiles }

// secureCreated does nothing here: the file layer is not offered on this platform.
func secureCreated(string) error { return fileFailure(errUnsupportedFiles) }
