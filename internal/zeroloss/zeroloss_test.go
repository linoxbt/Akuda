package zeroloss

import (
	"context"
	"strings"
	"testing"
)

func TestConfirms(t *testing.T) {
	for out, want := range map[string]bool{
		`{"on":true,"sync":true,"heard_seconds":1.5}`:  true,
		`{"on":true,"sync":true,"heard_seconds":30}`:   false,
		`{"on":true,"sync":true,"heard_seconds":null}`: false,
		`{"on":true,"sync":false,"heard_seconds":1}`:   false,
	} {
		if s, err := Parse(out); err != nil || s.Confirms() != want {
			t.Errorf("%s: %v, %v", out, s.Confirms(), err)
		}
	}
	if _, err := Parse("psql: error"); err == nil {
		t.Error("an answer that is no JSON was accepted")
	}
}

// Commits must not wait for a receiver that is not there, or that lacks something.
func TestEnableRefuses(t *testing.T) {
	for name, state := range map[string]string{
		"nobody attached": `{"attached":"","caught_up":false,"synchronous_commit":"on"}`,
		"still preparing": `{"attached":"akuda_receiver_preparing","caught_up":true,"synchronous_commit":"on"}`,
		"behind":          `{"attached":"akuda_receiver","caught_up":false,"synchronous_commit":"on"}`,
		"commit is local": `{"attached":"akuda_receiver","caught_up":true,"synchronous_commit":"local"}`,
	} {
		asked := 0
		err := Enable(context.Background(), func(_ context.Context, statements ...string) (string, error) {
			asked++
			return state, nil
		})
		if err == nil || asked != 1 {
			t.Errorf("%s: %v after %d statements", name, err, asked)
		}
	}
}

func TestPrepareRefusesAQuote(t *testing.T) {
	err := Prepare(context.Background(), func(context.Context, ...string) (string, error) { t.Error("it ran"); return "", nil }, "x'; drop table a; --")
	if err == nil || !strings.Contains(err.Error(), "verifier") {
		t.Error(err)
	}
}
