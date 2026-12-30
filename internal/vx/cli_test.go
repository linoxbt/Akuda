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

// Remove deletes what this finds, so it must find nothing else.
func TestParseMarked(t *testing.T) {
	list := `{"disks":[{"id":"a","labels":{"akuda-lineage":"lin_1"}},{"id":"b","labels":{"akuda-lineage":"lin_2"}},{"id":"c","labels":{}},{"id":"d"}]}`
	for _, c := range []struct {
		name, printed, value string
		want                 int
		ok                   bool
	}{
		{"one", list, "lin_1", 1, true},
		{"none", list, "lin_3", 0, true},
		{"no value matches no label", list, "", 0, true},
		{"empty list", `{"disks":[]}`, "lin_1", 0, true},
		{"no list", `{}`, "lin_1", 0, false},
		{"two lists", `{"a":[],"b":[]}`, "lin_1", 0, false},
		{"not JSON", `error`, "lin_1", 0, false},
	} {
		found, err := parseMarked([]byte(c.printed), lineageLabel, c.value)
		if len(found) != c.want || (err == nil) != c.ok {
			t.Errorf("%s: %d found, %v", c.name, len(found), err)
		}
	}
}

func TestParsePort(t *testing.T) {
	p, err := parsePort([]byte(`{"address":"10.132.0.2","from":["10.0.0.0/8"],"id":"prt_1","port":31763,"to":{"machine":"mch_1","net":"eth0","port":5432}}`))
	if err != nil || p.To == nil || p.To.Machine != "mch_1" || p.Port != 31763 || len(p.From) != 1 {
		t.Errorf("%+v %v", p, err)
	}
	if p, err := parsePort([]byte(`{"address":"10.132.0.2","from":[],"id":"prt_1","port":31763}`)); err != nil || p.To != nil {
		t.Errorf("a port that leads nowhere: %+v %v", p, err)
	}
	if _, err := parsePort([]byte(`{}`)); err == nil {
		t.Error("nothing was taken for a port")
	}
}

func TestParsePoint(t *testing.T) {
	disks, err := parsePoint([]byte(`{"id":"pnt_1","disks":[{"name":"boot","disk":"dsk_1"},{"name":"data","disk":"dsk_2"}]}`))
	if err != nil || disks["boot"] != "dsk_1" || disks["data"] != "dsk_2" {
		t.Errorf("%v, %v", disks, err)
	}
	for _, bad := range []string{"", "{}", `{"disks":[{"name":"boot","disk":"dsk_1"}]}`, `{"disks":[{"name":"boot","disk":"a"},{"name":"other","disk":"b"}]}`} {
		if _, err := parsePoint([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestPhaseOfAMachineThatGoesToSleep(t *testing.T) {
	for _, c := range []struct{ phase, wanted, want string }{
		{"running", "running", "running"}, {"running", "", "running"},
		{"running", "hibernated", "to be hibernated"}, {"hibernated", "hibernated", "hibernated"},
	} {
		if got := (machineState{Phase: c.phase, Wanted: c.wanted}).phase(); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
