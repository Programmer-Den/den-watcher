// Package awayport serves the away port: the one port of a hub that phones
// send their usage to from outside the local network, over HTTPS with the
// hub's own certificate, which their apps trust by its key alone.
package awayport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"math/big"
	"time"
)

// certificateLife is how long the certificate is valid. The apps check only
// its key, which is kept for good, so it never has to be replaced.
const certificateLife = 100 * 365 * 24 * time.Hour

const keySchema = `
CREATE TABLE IF NOT EXISTS away_key (
	id  INTEGER PRIMARY KEY CHECK (id = 1), -- there is only one key
	key BLOB NOT NULL -- PKCS #8 DER
);
`

// Certificate is the away port's self-signed certificate, made at each start
// from the key kept in the database, so its pin stays the same.
type Certificate struct {
	tls *tls.Certificate
	// Pin is the SHA-256 of the certificate's SubjectPublicKeyInfo in
	// standard Base64, which the apps compare.
	Pin string
}

// OpenCertificate returns the certificate with the key kept in db, making
// the key the first time.
func OpenCertificate(ctx context.Context, db *sql.DB, now time.Time) (*Certificate, error) {
	if _, err := db.ExecContext(ctx, keySchema); err != nil {
		return nil, err
	}
	var der []byte
	err := db.QueryRowContext(ctx, `SELECT key FROM away_key WHERE id = 1`).Scan(&der)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var private *ecdsa.PrivateKey
	if err == nil {
		parsed, parseErr := x509.ParsePKCS8PrivateKey(der)
		if key, ok := parsed.(*ecdsa.PrivateKey); parseErr == nil && ok {
			private = key
		}
	}
	if private == nil {
		if der != nil {
			slog.Warn("the away port's key in the database could not be read, so a new one replaces it; each phone takes its certificate only after its next push at home")
		}
		if private, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return nil, err
		}
		if der, err = x509.MarshalPKCS8PrivateKey(private); err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO away_key (id, key) VALUES (1, ?)`, der); err != nil {
			return nil, err
		}
	}
	return makeCertificate(private, now)
}

// makeCertificate makes a self-signed certificate for private, valid from
// an hour before now, for clocks that are a little behind.
func makeCertificate(private *ecdsa.PrivateKey, now time.Time) (*Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "den-watcher away port"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certificateLife),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return &Certificate{
		tls: &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: leaf},
		Pin: base64.StdEncoding.EncodeToString(sum[:]),
	}, nil
}
