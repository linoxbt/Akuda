package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func request(t *testing.T, names ...string) []byte {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: names}, key)
	if err != nil {
		t.Fatal(err)
	}
	return encode("CERTIFICATE REQUEST", der)
}

func parse(t *testing.T, text []byte) *x509.Certificate {
	block, _ := pem.Decode(text)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func authority(t *testing.T, id, key string) Authority {
	a, err := NewAuthority(id, key)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWhoAcceptsACertificate(t *testing.T) {
	key := NewKey()
	shop, again, other := authority(t, "db_1", key), authority(t, "db_1", key), authority(t, "db_1", NewKey())
	text, err := shop.Sign(request(t, "evil.example"), []string{"10.1.2.3", "db.example"})
	if err != nil {
		t.Fatal(err)
	}
	cert := parse(t, text)
	for _, c := range []struct {
		name, host string
		root       Authority
		ok         bool
	}{
		{"the address", "10.1.2.3", shop, true},
		{"the name", "db.example", shop, true},
		{"a root that was made again from the kit", "10.1.2.3", again, true},
		{"another database's root", "10.1.2.3", other, false},
		{"another address", "10.1.2.4", shop, false},
		{"a name that only the machine asked for", "evil.example", shop, false},
	} {
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(c.root.Root())
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: c.host}); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if cert.IsCA {
		t.Error("the server could sign certificates itself")
	}
}

func TestDeriveKey(t *testing.T) {
	a, err := DeriveKey(strings.Repeat("a1", 32))
	b, _ := DeriveKey(strings.Repeat("a1", 32))
	c, _ := DeriveKey(strings.Repeat("a2", 32))
	if err != nil || a != b || a == c {
		t.Errorf("%v: same %v, different %v", err, a == b, a != c)
	}
	authority(t, "db_1", a)
	if _, err := DeriveKey("short"); err == nil {
		t.Error("it took a key that is none")
	}
}

func TestSignRefusesWhatIsNoRequest(t *testing.T) {
	a := authority(t, "db_1", NewKey())
	bad := request(t)
	bad[len(bad)/2] ^= 1
	for _, text := range [][]byte{nil, []byte("1\n"), a.Root(), bad} {
		if _, err := a.Sign(text, nil); err == nil {
			t.Errorf("it signed %q", text)
		}
	}
}
