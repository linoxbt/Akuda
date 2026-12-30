package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"time"

	"github.com/linoxbt/akuda/internal/pgfile"
)

// Outside of PGDATA, so that no base backup has it, and on the data disk, so that it
// is there after a restart. images/postgres/akuda.conf includes tlsConfig.
const (
	tlsDir    = "/var/lib/postgresql/data/tls"
	tlsFile   = tlsDir + "/server.pem" // the key and the certificate, so that they change together
	tlsNewKey = tlsDir + "/new.key"
	tlsConfig = tlsDir + "/postgresql.conf"
)

const tlsSettings = "ssl = on\nssl_cert_file = '" + tlsFile + "'\nssl_key_file = '" + tlsFile + "'\n"

// tlsRequest makes a new key for Postgres and prints a signing request for it.
func tlsRequest() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	request, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return err
	}
	if err := pgfile.Folder(tlsDir); err != nil {
		return err
	}
	if err := pgfile.Write(tlsNewKey, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})); err != nil {
		return err
	}
	return pem.Encode(os.Stdout, &pem.Block{Type: "CERTIFICATE REQUEST", Bytes: request})
}

// tlsInstall gives Postgres the new key with its certificate, and waits until a new
// connection gets that certificate.
func tlsInstall(encoded string) error {
	cert, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return errors.New("the certificate is not in base64")
	}
	key, err := os.ReadFile(tlsNewKey)
	if err != nil {
		return err
	}
	pair, err := tls.X509KeyPair(cert, key) // also checks that they belong together
	if err != nil {
		return err
	}
	if err := pgfile.Write(tlsFile, append(key, cert...)); err != nil {
		return err
	}
	if err := pgfile.Write(tlsConfig, []byte(tlsSettings)); err != nil {
		return err
	}
	if err := os.Remove(tlsNewKey); err != nil {
		return err
	}
	last := errors.New("not asked yet")
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		// Every time: a reload gets lost while Postgres starts.
		if out, err := exec.Command("gosu", "postgres", "psql", "-h", "/var/run/postgresql", "-U", "postgres", "-XAtqc", "select pg_reload_conf()").CombinedOutput(); err != nil {
			last = fmt.Errorf("%w: %s", err, out)
			continue
		}
		served, err := servedCertificate("127.0.0.1:5432")
		if err == nil && bytes.Equal(served, pair.Certificate[0]) {
			return nil
		}
		if last = err; err == nil {
			last = errors.New("it still shows another certificate")
		}
	}
	return fmt.Errorf("Postgres does not use the new certificate: %w", last)
}

// servedCertificate asks Postgres for TLS, as its clients do.
func servedCertificate(address string) ([]byte, error) {
	conn, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte{0, 0, 0, 8, 4, 210, 22, 47}); err != nil { // SSLRequest
		return nil, err
	}
	answer := make([]byte, 1)
	if _, err := io.ReadFull(conn, answer); err != nil {
		return nil, err
	}
	if answer[0] != 'S' {
		return nil, errors.New("it has no TLS")
	}
	// Whether the certificate is the right one is what the caller checks.
	secure := tls.Client(conn, &tls.Config{InsecureSkipVerify: true})
	if err := secure.Handshake(); err != nil {
		return nil, err
	}
	return secure.ConnectionState().PeerCertificates[0].Raw, nil
}
