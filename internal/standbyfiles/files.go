// Package standbyfiles says where a second server keeps what it received for its
// standbys. The receiver, the gateway and the commands on that server share it.
package standbyfiles

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

const (
	// Root has a folder for each database that has its standby here.
	Root = "/var/lib/akuda/standby"
	// Received has a link to a database's WAL folder under its standby's machine ID.
	Received = "/var/lib/akuda/received"

	// Stopped is a file in the WAL folder. It says that the receiver can never run again,
	// so that its last, partial file does not change any more.
	Stopped = "stopped"
	// Partial is the end of the name of the file that is still written to.
	Partial = ".partial"
)

var segment = regexp.MustCompile(`^[0-9A-F]{24}(\.partial)?$`)

// Segments returns the names of the complete WAL segments in a folder, in the order of
// the WAL, and the partial one, or "".
func Segments(folder string) (complete []string, partial string, err error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		switch name := e.Name(); {
		case !segment.MatchString(name):
		case strings.HasSuffix(name, Partial):
			partial = max(partial, name)
		default:
			complete = append(complete, name)
		}
	}
	// The timeline comes first in a name, and the place in the WAL after it.
	slices.SortFunc(complete, func(a, b string) int { return strings.Compare(a[8:]+a[:8], b[8:]+b[:8]) })
	return complete, partial, nil
}
