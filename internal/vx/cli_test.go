package vx

import (
	"strings"
	"testing"
)

// The objects are as vx 0.1.23 prints them.
func TestParseExec(t *testing.T) {
	for _, c := range []struct {
		name, printed, output string
		code                  int
		ended                 bool
	}{
		{"both streams", `{"output":"b3V0Cg=="}` + "\n" + `{"errors":"ZXJyCg=="}` + "\n" + `{"exited":{"code":5}}`, "err\nout\n", 5, true},
		{"success", `{"exited":{"code":0}}`, "", 0, true},
		{"the command's own 125", `{"exited":{"code":125}}`, "", 125, true},
		{"cut off", `{"output":"b3V0Cg=="}` + "\n" + `{"exi`, "out\n", 0, false},
		{"ended without a code", `{"exited":{}}`, "", 0, false},
		{"nothing", "", "", 0, false},
	} {
		output, code, ended := parseExec([]byte(c.printed))
		if output != c.output || code != c.code || ended != c.ended {
			t.Errorf("%s: %q %d %v", c.name, output, code, ended)
		}
	}
}

func TestFollowerKeepsTheEnd(t *testing.T) {
	f := &follower{}
	for range 3 {
		f.Write([]byte(strings.Repeat("x", keptLogs/2)))
	}
	f.Write([]byte("FATAL"))
	if text := f.text(); len(text) != keptLogs || !strings.HasSuffix(text, "xFATAL") {
		t.Errorf("%d bytes", len(text))
	}
}
