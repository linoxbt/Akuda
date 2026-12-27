package policy

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	bucket = "akuda-test"
	linA   = "lin_01JAAAAAAAAAAAAAAAAAAAAAAA"
	linB   = "lin_01JBBBBBBBBBBBBBBBBBBBBBBB"
	walgA  = "/" + bucket + "/akuda/v1/lineages/" + linA + "/walg/"
	walgB  = "/" + bucket + "/akuda/v1/lineages/" + linB + "/walg/"
	wal    = "wal_005/000000010000000000000003.zst"
	list   = "list-type=2&prefix="
	pfxA   = "akuda/v1/lineages/" + linA + "/walg/"
)

var now = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

func owner() Facts {
	return Facts{
		MachineID: "m-owner",
		Machine:   &Machine{ID: "m-owner", Own: linA},
		Own:       &Lineage{ID: linA, OwnerMachine: "m-owner"},
	}
}

// reader is a machine in the middle of a restore: it reads A and owns B.
func reader() Facts {
	return Facts{
		MachineID: "m-reader",
		Machine:   &Machine{ID: "m-reader", Own: linB, Read: []string{linA}, ReadUntil: now.Add(6 * time.Hour)},
		Own:       &Lineage{ID: linB, OwnerMachine: "m-reader"},
	}
}

// stranger is a known machine with no record, which is what a fork is.
func stranger() Facts { return Facts{MachineID: "m-fork"} }

func with(f Facts, change func(*Facts)) Facts { change(&f); return f }

func run(t *testing.T, f Facts, method, path, query string, h http.Header) (Request, Decision) {
	t.Helper()
	req, err := Classify(method, path, query, h, bucket)
	if err != nil {
		return req, refuse(http.StatusForbidden, RoleNone, err.Error())
	}
	return req, Decide(f, req, now)
}

// TestGatewayTable has every row of the gateway table in docs/SPEC.md, against every
// column. All requests aim at lineage A.
func TestGatewayTable(t *testing.T) {
	copyHeader := http.Header{"X-Amz-Copy-Source": {bucket + "/" + pfxA + wal}}
	rows := []struct {
		row, method, path, query string
		header                   http.Header
		action                   Action
		owner, reader, other     bool
	}{
		{"GET /whoami", "GET", "/whoami", "", nil, ActionWhoAmI, true, true, true},

		{"GET in the lineage", "GET", walgA + wal, "", nil, ActionGetObject, true, true, false},
		{"GET with x-id", "GET", walgA + wal, "x-id=GetObject", nil, ActionGetObject, true, true, false},
		{"HEAD in the lineage", "HEAD", walgA + wal, "", nil, ActionHeadObject, true, true, false},

		{"LIST in the lineage", "GET", "/" + bucket, list + pfxA, nil, ActionListObjects, true, true, false},
		{"LIST of a subfolder", "GET", "/" + bucket + "/", list + pfxA + "basebackups_005/&delimiter=%2F", nil, ActionListObjects, true, true, false},

		{"PUT", "PUT", walgA + wal, "x-id=PutObject", nil, ActionPutObject, true, false, false},
		{"POST create multipart", "POST", walgA + "big.tar", "uploads=", nil, ActionCreateMultipart, true, false, false},
		{"PUT upload part", "PUT", walgA + "big.tar", "partNumber=1&uploadId=u1", nil, ActionUploadPart, true, false, false},
		{"POST complete multipart", "POST", walgA + "big.tar", "uploadId=u1", nil, ActionCompleteMultipart, true, false, false},

		{"Abort own multipart", "DELETE", walgA + "big.tar", "uploadId=u1", nil, ActionAbortMultipart, true, false, false},

		{"DELETE object", "DELETE", walgA + wal, "", nil, ActionDeleteObject, false, false, false},
		{"DELETE object version", "DELETE", walgA + wal, "versionId=v1", nil, ActionDeleteObject, false, false, false},
		{"DELETE with empty uploadId", "DELETE", walgA + wal, "uploadId=", nil, ActionDeleteObject, false, false, false},
		{"POST bulk delete", "POST", "/" + bucket, "delete=", nil, ActionDeleteObjects, false, false, false},

		{"Copy object", "PUT", walgA + wal, "", copyHeader, ActionCopyObject, false, false, false},
		{"Copy as a part", "PUT", walgA + wal, "partNumber=1&uploadId=u1", copyHeader, ActionCopyObject, false, false, false},
		{"Path outside walg: meta.json", "GET", "/" + bucket + "/akuda/v1/lineages/" + linA + "/meta.json", "", nil, ActionGetObject, false, false, false},
		{"Path outside walg: PUT meta.json", "PUT", "/" + bucket + "/akuda/v1/lineages/" + linA + "/meta.json", "", nil, ActionPutObject, false, false, false},
		{"Path outside lineages: machine record", "PUT", "/" + bucket + "/akuda/v1/machines/m-fork.json", "", nil, ActionPutObject, false, false, false},
		{"Path outside lineages: database record", "GET", "/" + bucket + "/akuda/v1/databases/db_1.json", "", nil, ActionGetObject, false, false, false},
	}
	for _, r := range rows {
		for _, c := range []struct {
			column string
			facts  Facts
			want   bool
		}{{"owner", owner(), r.owner}, {"read grant", reader(), r.reader}, {"anyone else", stranger(), r.other}} {
			t.Run(r.row+"/"+c.column, func(t *testing.T) {
				req, d := run(t, c.facts, r.method, r.path, r.query, r.header)
				if req.Action != r.action {
					t.Errorf("action = %s, want %s", req.Action, r.action)
				}
				if d.Allow != c.want {
					t.Errorf("allow = %v (%s), want %v", d.Allow, d.Reason, c.want)
				}
				if !d.Allow && d.Status != http.StatusForbidden {
					t.Errorf("status = %d, want 403", d.Status)
				}
			})
		}
	}
}

// TestWriteOnce: an owner that could overwrite could erase its own backups.
func TestWriteOnce(t *testing.T) {
	for _, r := range []struct {
		method, query string
		want          bool
	}{
		{"PUT", "", true},
		{"POST", "uploadId=u1", true},
		{"PUT", "partNumber=1&uploadId=u1", false},
		{"POST", "uploads=", false},
		{"DELETE", "uploadId=u1", false},
		{"GET", "", false},
	} {
		req, d := run(t, owner(), r.method, walgA+wal, r.query, nil)
		if !d.Allow || d.WriteOnce != r.want {
			t.Errorf("%s: allow = %v, write once = %v, want %v", req.Action, d.Allow, d.WriteOnce, r.want)
		}
	}
}

func TestWhoAmI(t *testing.T) {
	for _, c := range []struct {
		name  string
		facts Facts
		owned string
	}{
		{"owner", owner(), linA},
		{"restoring machine owns its new lineage", reader(), linB},
		{"fork owns nothing", stranger(), ""},
		{"drill reads but owns nothing", with(reader(), func(f *Facts) { f.Machine.Own = ""; f.Own = nil }), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, d := run(t, c.facts, "GET", "/whoami", "", nil); !d.Allow {
				t.Errorf("refused: %s", d.Reason)
			}
			if got := c.facts.OwnedLineage(); got != c.owned {
				t.Errorf("owned = %q, want %q", got, c.owned)
			}
		})
	}
	for _, r := range [][3]string{{"POST", "/whoami", ""}, {"GET", "/whoami", "a=b"}, {"GET", "/whoami/", ""}} {
		if _, d := run(t, owner(), r[0], r[1], r[2], nil); d.Allow {
			t.Errorf("allowed %v", r)
		}
	}
}

// TestBothRecordsMustAgree: each case breaks one link between the machine
// record, the lineage record and the caller.
func TestBothRecordsMustAgree(t *testing.T) {
	for name, f := range map[string]Facts{
		"machine record missing":               with(owner(), func(f *Facts) { f.Machine = nil }),
		"machine record owns nothing":          with(owner(), func(f *Facts) { f.Machine.Own = "" }),
		"machine record is for another":        with(owner(), func(f *Facts) { f.Machine.ID = "m-other" }),
		"machine record names another lineage": with(owner(), func(f *Facts) { f.Machine.Own = linB }),
		"lineage record missing":               with(owner(), func(f *Facts) { f.Own = nil }),
		"lineage record names another owner":   with(owner(), func(f *Facts) { f.Own.OwnerMachine = "m-other" }),
		"lineage record is for another":        with(owner(), func(f *Facts) { f.Own.ID = linB }),
		"fork: parent's records, own identity": with(owner(), func(f *Facts) { f.MachineID = "m-fork" }),
		"caller unknown":                       with(owner(), func(f *Facts) { f.MachineID = "" }),
	} {
		t.Run(name, func(t *testing.T) {
			for _, method := range []string{"PUT", "GET"} {
				if _, d := run(t, f, method, walgA+wal, "", nil); d.Allow || d.Status != 403 {
					t.Errorf("%s: %+v, want 403", method, d)
				}
			}
		})
	}
}

func TestOwnerIsConfinedToItsLineage(t *testing.T) {
	for _, r := range [][3]string{
		{"GET", walgB + wal, ""}, {"PUT", walgB + wal, ""},
		{"DELETE", walgB + wal, "uploadId=u1"},
		{"GET", "/" + bucket, list + strings.Replace(pfxA, linA, linB, 1)},
	} {
		if _, d := run(t, owner(), r[0], r[1], r[2], nil); d.Allow {
			t.Errorf("owner of A was allowed %v", r)
		}
	}
}

func TestReadGrantTime(t *testing.T) {
	for _, c := range []struct {
		name  string
		until time.Time
		want  bool
	}{
		{"one second left", now.Add(time.Second), true},
		{"ends now", now, false},
		{"ended", now.Add(-time.Second), false},
		{"no end time is no grant", time.Time{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := with(reader(), func(f *Facts) { f.Machine.ReadUntil = c.until })
			if _, d := run(t, f, "GET", walgA+wal, "", nil); d.Allow != c.want {
				t.Errorf("allow = %v, want %v", d.Allow, c.want)
			}
			if _, d := run(t, f, "PUT", walgB+wal, "", nil); !d.Allow {
				t.Error("the grant's end must not touch the machine's own lineage")
			}
		})
	}
}

// TestLookupFailure: a failed lookup refuses everything with 503, whoami too.
// Answering "no role" would make a real owner switch off its own archiving.
func TestLookupFailure(t *testing.T) {
	f := with(owner(), func(f *Facts) { f.LookupErr = errors.New("r2 timeout") })
	for _, r := range [][2]string{{"GET", "/whoami"}, {"GET", walgA + wal}, {"PUT", walgA + wal}} {
		if _, d := run(t, f, r[0], r[1], "", nil); d.Allow || d.Status != http.StatusServiceUnavailable {
			t.Errorf("%v: %+v, want 503", r, d)
		}
	}
	if f.OwnedLineage() != "" {
		t.Error("ownership reported after a failed lookup")
	}
}

// TestPathTricks sends each path as the owner of A, so that only the path rules
// can refuse it.
func TestPathTricks(t *testing.T) {
	b := "/" + bucket + "/"
	for name, path := range map[string]string{
		"dot-dot to another lineage":      walgA + "../../" + linB + "/walg/" + wal,
		"dot-dot to meta.json":            walgA + "../meta.json",
		"trailing dot-dot":                walgA + "..",
		"single dot":                      walgA + "./" + wal,
		"encoded dot-dot":                 walgA + "%2e%2e/meta.json",
		"half-encoded dot-dot":            walgA + ".%2E/meta.json",
		"encoded slash":                   walgA + "wal_005%2fx",
		"encoded slash, upper case":       walgA + "wal_005%2Fx",
		"dot-dot with encoded slash":      walgA + "..%2f..%2fx",
		"doubly encoded slash":            walgA + "a%252fb",
		"doubly encoded dot-dot":          walgA + "%252e%252e/meta.json",
		"double slash":                    walgA + "/" + wal,
		"double slash at the start":       "/" + walgA + wal,
		"double slash after bucket":       b + "/akuda/v1/lineages/" + linA + "/walg/x",
		"backslash":                       walgA + `..\meta.json`,
		"encoded backslash":               walgA + "..%5cmeta.json",
		"NUL byte":                        walgA + "x%00",
		"newline":                         walgA + "x%0a",
		"broken encoding":                 walgA + "x%zz",
		"plus sign":                       walgA + "a+b",
		"not absolute":                    strings.TrimPrefix(walgA+wal, "/"),
		"empty":                           "",
		"other bucket":                    "/other/" + pfxA + wal,
		"bucket name as a prefix":         "/" + bucket + "2/" + pfxA + wal,
		"folder itself":                   walgA,
		"object ending in a slash":        walgA + "x/",
		"sibling folder walg2":            b + "akuda/v1/lineages/" + linA + "/walg2/x",
		"upper-case WALG":                 b + "akuda/v1/lineages/" + linA + "/WALG/x",
		"lineage ID with a suffix":        b + "akuda/v1/lineages/" + linA + "X/walg/x",
		"lineage ID cut short":            b + "akuda/v1/lineages/lin_01J/walg/x",
		"archive below some other prefix": b + "x/" + pfxA + wal,
	} {
		t.Run(name, func(t *testing.T) {
			for _, method := range []string{"GET", "PUT"} {
				if _, d := run(t, owner(), method, path, "", nil); d.Allow || d.Status != 403 {
					t.Errorf("%s %q: %+v, want 403", method, path, d)
				}
			}
		})
	}
}

func TestListPrefixTricks(t *testing.T) {
	for name, query := range map[string]string{
		"no prefix":               "list-type=2",
		"empty prefix":            list,
		"whole bucket":            list + "akuda/",
		"all lineages":            list + "akuda/v1/lineages/",
		"start of a lineage ID":   list + "akuda/v1/lineages/lin_01J",
		"lineage, not walg":       list + "akuda/v1/lineages/" + linA + "/",
		"walg without its slash":  list + strings.TrimSuffix(pfxA, "/"),
		"dot-dot":                 list + pfxA + "../",
		"encoded dot-dot":         list + pfxA + "%2e%2e%2f",
		"prefix given twice":      list + pfxA + "&prefix=akuda/",
		"list of object versions": "versions=&prefix=" + pfxA,
		"list of uploads":         "uploads=&prefix=" + pfxA,
	} {
		t.Run(name, func(t *testing.T) {
			if _, d := run(t, owner(), "GET", "/"+bucket, query, nil); d.Allow {
				t.Errorf("allowed %q", query)
			}
		})
	}
}

// TestUnlistedOperations: what the table does not name is refused, even to the
// owner and inside its own archive.
func TestUnlistedOperations(t *testing.T) {
	for _, r := range [][3]string{
		{"GET", walgA + wal, "acl="}, {"PUT", walgA + wal, "acl="},
		{"PUT", walgA + wal, "tagging="}, {"PUT", walgA + wal, "retention="},
		{"GET", walgA + wal, "versionId=v1"},
		{"GET", walgA + wal, "X-Amz-Signature=abc"},
		{"PUT", walgA + wal, "partNumber=1"}, {"PUT", walgA + wal, "uploadId=u1"},
		{"POST", walgA + wal, ""}, {"POST", walgA + wal, "uploads=&uploadId=u1"},
		{"PATCH", walgA + wal, ""}, {"OPTIONS", walgA + wal, ""}, {"put", walgA + wal, ""},
		{"PUT", "/" + bucket, ""}, {"DELETE", "/" + bucket, ""}, {"HEAD", "/" + bucket, ""},
		{"GET", "/" + bucket, "policy="}, {"GET", "/", ""},
	} {
		if _, d := run(t, owner(), r[0], r[1], r[2], nil); d.Allow {
			t.Errorf("allowed %v", r)
		}
	}
}

func TestZeroValuesRefuse(t *testing.T) {
	if (Decision{}).Allow || Decide(Facts{}, Request{}, now).Allow || Decide(owner(), Request{}, now).Allow {
		t.Error("a zero value was allowed")
	}
	if _, err := Classify("GET", walgA+wal, "", nil, ""); err == nil {
		t.Error("an empty bucket name was accepted")
	}
}

// FuzzOwnerStaysInside: whatever is sent, the owner of A never gets a key
// outside A's archive, never deletes, and a fork gets nothing but whoami.
func FuzzOwnerStaysInside(f *testing.F) {
	f.Add("GET", walgA+wal, "")
	f.Add("PUT", walgA+"%2e%2e/x", "partNumber=1&uploadId=u")
	f.Add("GET", "/"+bucket, list+pfxA)
	f.Add("DELETE", walgA+wal, "uploadId=u1")
	f.Fuzz(func(t *testing.T, method, path, query string) {
		req, err := Classify(method, path, query, nil, bucket)
		if err != nil || req.Action == ActionWhoAmI {
			return
		}
		if d := Decide(owner(), req, now); d.Allow {
			if !strings.HasPrefix(req.Key, pfxA) || strings.Contains(req.Key, "..") {
				t.Fatalf("owner reached %q", req.Key)
			}
			if method == "DELETE" && req.Action != ActionAbortMultipart {
				t.Fatal("owner deleted")
			}
		}
		if Decide(stranger(), req, now).Allow {
			t.Fatalf("fork reached %q", req.Key)
		}
	})
}
