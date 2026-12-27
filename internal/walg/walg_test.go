package walg

import (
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
