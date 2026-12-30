package policy

import (
	"testing"
	"time"
)

func TestServerGone(t *testing.T) {
	for name, c := range map[string]struct {
		s    Silence
		want bool
	}{
		"silent for long enough":                  {Silence{true, 6 * time.Second, 24}, true},
		"a short break":                           {Silence{true, 5900 * time.Millisecond, 23}, false},
		"the second server itself was held up":    {Silence{true, time.Minute, 4}, false},
		"both have just started":                  {Silence{false, time.Minute, 240}, false},
		"it has never answered since a long time": {Silence{false, 3 * time.Minute, 720}, true},
	} {
		if got := ServerGone(c.s); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestMaybeGone(t *testing.T) {
	for name, c := range map[string]struct {
		s    Silence
		want bool
	}{
		"silent for two seconds":               {Silence{true, 2 * time.Second, 8}, true},
		"one lost answer":                      {Silence{true, time.Second, 4}, false},
		"the second server itself was held up": {Silence{true, time.Minute, 4}, false},
	} {
		if got := MaybeGone(c.s); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
