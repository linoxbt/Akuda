package policy

import "time"

// Silence is what a second server knows of a first one that does not answer.
type Silence struct {
	Seen       bool // it has answered at least once since the watch began
	For        time.Duration
	Unanswered int // probes since the last answer, four each second
}

const (
	maybeAfter = 2 * time.Second
	goneAfter  = 6 * time.Second
	// After the second server has started, both may have lost their power at the same time.
	// Then the first one gets time to start too.
	neverSeenAfter = 3 * time.Minute
)

// ServerGone decides whether a second server may take over by itself. It is a guess, and a
// wrong one costs a switch: the fence is what keeps confirmed writes safe. A second server
// that was itself held up has sent few probes, so its own pause does not count as silence.
func ServerGone(s Silence) bool {
	needed := goneAfter
	if !s.Seen {
		needed = neverSeenAfter
	}
	return s.For >= needed && s.Unanswered >= int(needed.Seconds()*4*3/4)
}

// MaybeGone decides whether the second server gets its standby ready, which takes some
// seconds if it sleeps. It changes nothing for the first server, so it needs less silence.
func MaybeGone(s Silence) bool {
	return s.For >= maybeAfter && s.Unanswered >= int(maybeAfter.Seconds()*4*3/4)
}
