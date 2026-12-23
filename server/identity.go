package main

// The server's identity: a key and certificate it makes for itself the
// first time it starts, kept in data/identity.pem. Every connection is
// encrypted with it (TLS). There is no authority behind the certificate;
// instead each client remembers the identity of every server it has joined
// and refuses to carry on if it ever changes, the way SSH does.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// identityName is the name inside the certificate. Clients check for this
// name, not for the address they connected to.
const identityName = "teravoid"

type identity struct {
	cfg  *tls.Config
	pem  string // the certificate, sent to clients before encryption starts
	mark string // its fingerprint: SHA-256 of the certificate, in hex
}

// secure returns the server's identity, making it on first use.
func (s *server) secure() *identity {
	s.idOnce.Do(func() {
		id, err := loadIdentity(filepath.Join(s.dir, "identity.pem"))
		if err != nil {
			log.Fatalf("server identity: %v", err)
		}
		s.id = id
	})
	return s.id
}

func loadIdentity(path string) (*identity, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if data, err = newIdentity(); err != nil {
			return nil, err
		}
		if err = os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
		log.Printf("made a new server identity: %s", path)
	} else if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read (%v). Restore it from a backup; or delete it to make a new identity, after which every player is warned that the server has changed", path, err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return &identity{
		// No session tickets: Godot's TLS (mbedTLS) treats a ticket that arrives
		// after the handshake as an error and drops the connection, which
		// showed up as a "write error" on some joins and not others.
		cfg:  &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, SessionTicketsDisabled: true},
		pem:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})),
		mark: hex.EncodeToString(sum[:]),
	}, nil
}

// newIdentity makes a key and a certificate for it that does not expire in
// any server's lifetime.
func newIdentity() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: identityName},
		DNSNames:              []string{identityName},
		NotBefore:             time.Now().Add(-24 * time.Hour),
		NotAfter:              time.Now().AddDate(100, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(out, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})...), nil
}

// shortMark is the start of a fingerprint in groups of four, easy to read out.
func shortMark(mark string) string {
	var parts []string
	for i := 0; i+4 <= len(mark) && i < 16; i += 4 {
		parts = append(parts, mark[i:i+4])
	}
	return strings.Join(parts, " ")
}

// readFirst is a connection whose first bytes may already sit in a reader.
type readFirst struct {
	net.Conn
	r io.Reader
}

func (c readFirst) Read(b []byte) (int, error) { return c.r.Read(b) }
