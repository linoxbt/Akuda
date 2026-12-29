// Package certs makes the certificates with which a database's clients check that
// they have reached it, and puts them into its machine.
package certs

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/vx"
)

const lifetime = 10 * 365 * 24 * time.Hour

// An authority's certificate is made again wherever its key is, so its dates must
// not depend on when that happens.
var authorityFrom = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Authority signs the certificates of one database or one fork, and of nothing else.
type Authority struct {
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
}

// NewKey returns a new authority's private key as hex digits.
func NewKey() string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err) // there is no source of chance
	}
	raw, err := key.Bytes()
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(raw)
}

// DeriveKey is for a database whose recovery kit has no authority key yet. It always
// gives the same key for an encryption key.
func DeriveKey(encryptionKey string) (string, error) {
	secret, err := hex.DecodeString(encryptionKey)
	if err != nil || len(secret) != 32 {
		return "", errors.New("the encryption key is not valid")
	}
	for try := 0; ; try++ { // nearly every number is a key
		raw, err := hkdf.Key(sha256.New, secret, nil, fmt.Sprintf("akuda certificate authority %d", try), 32)
		if err != nil {
			return "", err
		}
		if _, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err == nil {
			return hex.EncodeToString(raw), nil
		}
	}
}

// NewAuthority returns the authority of a database or a fork, by its ID and its key.
func NewAuthority(id, hexKey string) (Authority, error) {
	raw, err := hex.DecodeString(hexKey)
	if err != nil {
		return Authority{}, errors.New("the authority's key is not valid") // the error could quote it
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return Authority{}, errors.New("the authority's key is not valid")
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{"Akuda"}, CommonName: "Akuda " + id},
		NotBefore: authorityFrom, NotAfter: authorityFrom.Add(3 * lifetime),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return Authority{}, err
	}
	cert, err := x509.ParseCertificate(der)
	return Authority{key, cert}, err
}

// Root is the certificate that clients need. It is no secret.
func (a Authority) Root() []byte { return encode("CERTIFICATE", a.cert.Raw) }

// Sign makes a certificate for the key in a signing request. It takes nothing else
// from the request: the hosts, names or IP addresses, are what the caller says.
func (a Authority) Sign(request []byte, hosts []string) ([]byte, error) {
	block, _ := pem.Decode(request)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, errors.New("the machine did not print a signing request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err == nil {
		err = csr.CheckSignature()
	}
	if err != nil {
		return nil, fmt.Errorf("the machine's signing request: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: a.cert.Subject,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(lifetime),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	template.Subject.CommonName += " server"
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else if host != "" {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, csr.PublicKey, a.key)
	if err != nil {
		return nil, err
	}
	return encode("CERTIFICATE", der), nil
}

func encode(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

// Install gives a machine's Postgres a new key and a certificate for the hosts, and
// returns once new connections get it. The key never leaves the machine.
func Install(ctx context.Context, machines vx.Machines, machine string, a Authority, hosts ...string) error {
	run := func(args ...string) (string, error) {
		out, code, err := machines.Exec(ctx, machine, "root", append([]string{"akuda-wal"}, args...)...)
		if err == nil && code != 0 {
			err = errors.New(strings.TrimSpace(out))
		}
		if err != nil {
			return "", fmt.Errorf("the certificate of machine %s: %w", machine, err)
		}
		return out, nil
	}
	out, err := run("tls-request")
	if err != nil {
		return err
	}
	cert, err := a.Sign([]byte(out[max(0, bytes.Index([]byte(out), []byte("-----BEGIN"))):]), hosts)
	if err != nil {
		return err
	}
	_, err = run("tls-install", base64.StdEncoding.EncodeToString(cert))
	return err
}
