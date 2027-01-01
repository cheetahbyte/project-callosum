package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"strings"
	"time"
)

const fingerprintPrefix = "sha256:"

var ErrPlaintextRefused = errors.New("plaintext is allowed only on a loopback address")

var ErrPinMismatch = errors.New("server certificate does not match the enrolled fingerprint")

type Listener struct {
	listener net.Listener
}

// Valid reports whether l was opened by Listen. It does not check whether
// the listener has since been closed.
func (l *Listener) Valid() bool { return l != nil && l.listener != nil }

func (l *Listener) Accept() (net.Conn, error) { return l.listener.Accept() }

func (l *Listener) Close() error { return l.listener.Close() }

func (l *Listener) Addr() net.Addr { return l.listener.Addr() }

func Listen(ctx context.Context, address string, config *tls.Config) (*Listener, error) {
	if config == nil {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("listen address %q: %w", address, err)
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("listen on %s: %w; configure TLS", address, ErrPlaintextRefused)
		}
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if config != nil {
		listener = tls.NewListener(listener, config)
	}
	return &Listener{listener: listener}, nil
}

func ServerTLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
}

func LoadOrCreateCertificate(certPath, keyPath string) (tls.Certificate, error) {
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
		certPEM, keyPEM, err := generateCertificate(time.Now())
		if err != nil {
			return tls.Certificate{}, err
		}
		if err := writeFileAtomic(keyPath, keyPEM); err != nil {
			return tls.Certificate{}, fmt.Errorf("store runtime key: %w", err)
		}
		if err := writeFileAtomic(certPath, certPEM); err != nil {
			return tls.Certificate{}, fmt.Errorf("store runtime certificate: %w", err)
		}
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load runtime certificate: %w", err)
	}
	return cert, nil
}

func generateCertificate(now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate runtime key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, fmt.Errorf("generate runtime certificate: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "callosum runtime"},
		DNSNames:              []string{"callosum-runtime"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("generate runtime certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("encode runtime key: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func Fingerprint(cert tls.Certificate) (string, error) {
	if len(cert.Certificate) == 0 {
		return "", errors.New("no certificate")
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return fingerprintPrefix + hex.EncodeToString(sum[:]), nil
}

func pinnedTLS(fingerprint string) (*tls.Config, error) {
	digits, ok := strings.CutPrefix(fingerprint, fingerprintPrefix)
	want, err := hex.DecodeString(digits)
	if !ok || err != nil || len(want) != sha256.Size {
		return nil, errors.New("certificate fingerprint must be \"sha256:\" and 64 hex digits")
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, //nolint:gosec // G402: replaced by the pin check in VerifyConnection.
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return ErrPinMismatch
			}
			got := sha256.Sum256(state.PeerCertificates[0].Raw)
			if subtle.ConstantTimeCompare(got[:], want) != 1 {
				return ErrPinMismatch
			}
			return nil
		},
	}, nil
}
