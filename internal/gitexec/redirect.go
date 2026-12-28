package gitexec

import (
	"errors"
	"regexp"
	"strings"
)

// redirectLines are the lines git writes when the server answered an HTTP request with a 3xx it did not
// follow, measured on git 2.47.3 with libcurl 8.14.1 under LC_ALL=C, which every command runs with (env.go),
// so the words are git's and curl's English whatever the user's locale (DEVDESK-1031):
//
//   - the first request (info/refs), not followed because a token comes with http.followRedirects=false:
//     `fatal: unable to access '<url>': The requested URL returned error: 301`;
//   - a POST (upload-pack), which git never follows:
//     `error: RPC failed; HTTP 307 curl 22 The requested URL returned error: 307`.
//
// Each is anchored at both ends of a whole line: a `remote:` line the server prints cannot pass for one. An
// older curl adds the reason phrase after the code (`... error: 301 Moved Permanently`), which the optional
// tail accepts.
var redirectLines = []*regexp.Regexp{
	regexp.MustCompile(`^fatal: unable to access '.*': The requested URL returned error: 3[0-9]{2}(?: .*)?$`),
	regexp.MustCompile(`^error: RPC failed; HTTP 3[0-9]{2} curl [0-9]+ .*$`),
}

// saysRedirected says whether git's standard error holds one of redirectLines.
func saysRedirected(stderr string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, re := range redirectLines {
			if re.MatchString(line) {
				return true
			}
		}
	}
	return false
}

// tokenRedirected is Result.TokenRedirected: the command was sent the forge token, failed, and git says the
// forge answered with a redirect it did not follow. A command that was sent no token is never one, whatever
// its output says.
func tokenRedirected(tokenSent bool, err error, stderr string) bool {
	return tokenSent && err != nil && saysRedirected(stderr)
}

// TokenRedirected says whether err is, or wraps, the failure of a command that was sent the forge token and
// that the forge answered with a redirect (Result.TokenRedirected): the remote's URL is not its final one.
func TokenRedirected(err error) bool {
	var exit *ExitError
	return errors.As(err, &exit) && exit.TokenRedirected
}
