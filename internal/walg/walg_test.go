package walg

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const lineage = "lin_01JAAAAAAAAAAAAAAAAAAAAAAA"

func TestNoKeyNoUpload(t *testing.T) {
	for _, key := range []string{"", "short", strings.Repeat("z", 64), strings.Repeat("a", 63)} {
		if _, err := (Config{Gateway: "http://g", Bucket: "b", Key: key}).Environ(lineage); err == nil {
			t.Errorf("key %q was accepted", key)
		}
	}
	if _, err := (Config{Key: strings.Repeat("a", 64)}).Environ("../x"); err == nil {
		t.Error("a bad lineage ID was accepted")
	}
}

func TestEnviron(t *testing.T) {
	t.Setenv("WALG_S3_PREFIX", "s3://elsewhere")
	env, err := Config{Gateway: "http://g", Bucket: "b", Key: strings.Repeat("a", 64)}.Environ(lineage)
	if err != nil {
		t.Fatal(err)
	}
	last := func(name string) (v string) {
		for _, e := range env {
			if s, ok := strings.CutPrefix(e, name+"="); ok {
				v = s
			}
		}
		return v
	}
	if got := last("WALG_S3_PREFIX"); got != "s3://b/akuda/v1/lineages/"+lineage+"/walg" {
		t.Errorf("prefix = %q", got)
	}
	if last("AWS_ENDPOINT") != "http://g" || !slices.Contains(pushSettings, "TOTAL_BG_UPLOADED_LIMIT=1") {
		t.Error("settings are missing")
	}
}

// Only the upload that does not ask first may tell WAL-G not to, and nothing may leak
// from one to the other: they are given the same slice.
func TestPushSettings(t *testing.T) {
	dir := t.TempDir()
	program := "#!/bin/sh\necho \"$WALG_PREVENT_WAL_OVERWRITE $S3_MAX_RETRIES $TOTAL_BG_UPLOADED_LIMIT $*\" >>" + dir + "/log\n"
	if err := os.WriteFile(filepath.Join(dir, "wal-g"), []byte(program), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	env, err := Config{Gateway: "http://g", Bucket: "b", Key: strings.Repeat("a", 64)}.Environ(lineage)
	if err != nil {
		t.Fatal(err)
	}
	env = slices.Grow(env, 20)
	for _, push := range []func(context.Context, []string, string) (int, error){PushUnasked, Push, PushUnasked, Push} {
		if code, err := push(t.Context(), env, "x"); code != 0 || err != nil {
			t.Fatal(code, err)
		}
	}
	got, _ := os.ReadFile(dir + "/log")
	want := strings.Repeat("false 2 1 wal-push x\ntrue 2 1 wal-push x\n", 2)
	if string(got) != want {
		t.Errorf("WAL-G was run with\n%swant\n%s", got, want)
	}
}
