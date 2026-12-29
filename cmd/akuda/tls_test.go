package main

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"strings"
	"testing"
)

// accepts says whether a client that has the root certificate in the file and calls
// 192.0.2.1, the address of the fake's ports, accepts a machine's certificate.
func (r *rig) accepts(rootFile, name string) bool {
	root, err := os.ReadFile(r.path(rootFile))
	if err != nil {
		r.t.Fatal(err)
	}
	roots, encoded := x509.NewCertPool(), ""
	roots.AppendCertsFromPEM(root)
	r.world(func(w *world) {
		for _, m := range w.Machines {
			if m.Name == name {
				encoded = m.Cert
			}
		}
	})
	text, _ := base64.StdEncoding.DecodeString(encoded)
	block, _ := pem.Decode(text)
	if block == nil {
		r.t.Fatalf("%s has no certificate", name)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		r.t.Fatal(err)
	}
	_, err = cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: "192.0.2.1"})
	return err == nil
}

func TestConnectionsAreChecked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	code, out, said := r.akuda("create", "other", "--kit", r.path("other.json"), "--kit-saved", "--from", onlyMe)
	if code != 0 {
		t.Fatalf("create: exit code %d: %s", code, said)
	}
	want(t, "create", out, "sslmode=verify-full&sslrootcert=other.crt", r.path("other.crt"))
	code, out, said = r.akuda("fork", "shop", "--name", "copy", "--from", onlyMe)
	if code != 0 {
		t.Fatalf("fork: exit code %d: %s", code, said)
	}
	want(t, "fork", out, "sslmode=verify-full&sslrootcert=copy.crt")
	if !r.accepts("other.crt", "other") || !r.accepts("copy.crt", "copy") {
		t.Error("a client does not accept its own database")
	}
	if r.accepts("other.crt", "copy") || r.accepts("copy.crt", "other") {
		t.Error("a client accepts another database")
	}

	raw, _ := os.ReadFile(r.path("other.json"))
	var kit map[string]string
	json.Unmarshal(raw, &kit)
	r.world(func(w *world) {
		if all := strings.Join(w.Calls, "\n"); kit["ca_key"] == "" || strings.Contains(all, kit["ca_key"]) {
			t.Error("the authority's key is not in the kit, or went to virtax")
		}
		// Each port leads to its machine only once that has its certificate.
		for _, id := range []string{"tls-install", "port route"} {
			if strings.Count(strings.Join(w.Calls, "\n"), id) != 2 {
				t.Errorf("%s was not called twice", id)
			}
		}
		if all := strings.Join(w.Calls, "\n"); strings.Index(all, "port route") < strings.Index(all, "tls-install") {
			t.Error("a port was routed before its machine had a certificate")
		}
	})
}

// A client keeps its root certificate for the life of the database.
func TestRestoreKeepsTheAuthority(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	var root []byte
	for _, name := range []string{"new", "newer"} {
		code, out, said := r.akuda("restore", "shop", "--kit", r.path("kit.json"), "--name", name, "--latest", "--from", onlyMe, "--replace")
		if code != 0 && name == "new" {
			t.Fatalf("exit code %d: %s", code, said)
		}
		if name == "new" {
			want(t, "restore", out, "sslrootcert=shop.crt")
			root, _ = os.ReadFile(r.path("shop.crt"))
			os.WriteFile(r.path("client.crt"), root, 0o600)
			os.Remove(r.path("shop.crt"))
		}
	}
	if !r.accepts("client.crt", "new") {
		t.Error("the client does not accept the restored database")
	}
	if !r.accepts("shop.crt", "new") {
		t.Error("the root that was made again does not fit")
	}
}

func TestWithoutACertificateNoPortOpens(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stopped()
	r.world(func(w *world) { w.NoCert = true })
	code, _, said := r.restore("--latest", "--from", onlyMe)
	if code == 0 || r.current() != oldLin {
		t.Errorf("exit code %d, current %s", code, r.current())
	}
	want(t, "restore", said, "certificate", "unchanged")
	r.world(func(w *world) {
		if w.Ports[0].To["machine"] != ownerID {
			t.Error("the port leads to a database without a certificate")
		}
	})
}
