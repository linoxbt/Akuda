package policy

import (
	"errors"
	"testing"
)

func TestReceivedIsForTheStandbyOnly(t *testing.T) {
	standby := Facts{MachineID: "m-standby", Received: true}
	unsure := standby
	unsure.LookupErr = errors.New("away")
	nobody := standby
	nobody.MachineID = ""
	for _, c := range []struct {
		name  string
		facts Facts
		want  bool
	}{{"standby", standby, true}, {"owner", owner(), false}, {"reader", reader(), false}, {"unsure", unsure, false}, {"unknown caller", nobody, false}} {
		if got := Decide(c.facts, Request{Action: ActionGetReceived}, now).Allow; got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if Decide(standby, Request{Action: ActionCurrent}, now).Allow || !Decide(owner(), Request{Action: ActionCurrent}, now).Allow {
		t.Error("only the owner of a lineage may ask whether it is the current one")
	}
}

func TestReceivedFile(t *testing.T) {
	for _, c := range []struct {
		complete, partial, stopped bool
		want                       string
	}{
		{true, false, false, "5"}, {true, true, true, "5"},
		{false, true, false, ""}, // still written to
		{false, true, true, "5.partial"}, {false, false, true, ""},
	} {
		if got := Received("5", c.complete, c.partial, c.stopped); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestMayTakeOver(t *testing.T) {
	for _, c := range []struct {
		current, follows, own, waits string
		ok, loses                    bool
	}{
		{"a", "a", "b", "a", true, false},
		{"b", "a", "b", "", true, false}, // run again
		{"c", "a", "b", "a", false, false},
		{"a", "a", "b", "", false, true}, // switched off, or never on
		{"a", "a", "b", "z", false, true},
		{"", "", "b", "", false, false},
		{"a", "a", "", "a", false, false},
	} {
		err := MayTakeOver(c.current, c.follows, c.own, c.waits)
		if (err == nil) != c.ok || errors.Is(err, ErrMayLose) != c.loses {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
