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

// ErrPlaintextRefused reports a listen address that would carry
// credentials in clear beyond this machine.
var ErrPlaintextRefused = errors.New("plaintext is allowed only on a loopback address")

// ErrPinMismatch reports a server certificate other than the enrolled one.
var ErrPinMismatch = errors.New("server certificate does not match the enrolled fingerprint")

// Listener is a TCP listener opened by Listen under the remote transport policy.
// Its zero value is not usable.
type Listener struct {
	listener net.Listener
}

// Valid reports whether l was opened by Listen. It does not check whether
// the listener has since been closed.
func (l *Listener) Valid() bool { return l != nil && l.listener != nil }

// Accept waits for and returns the next connection.
func (l *Listener) Accept() (net.Conn, error) { return l.listener.Accept() }

// Close closes the listener and unblocks any waiting Accept.
func (l *Listener) Close() error { return l.listener.Close() }

// Addr returns the bound address.
func (l *Listener) Addr() net.Addr { return l.listener.Addr() }

// Listen opens the network listener. With a nil config it serves plaintext,
// which it refuses unless address is a loopback IP address; a host name or
// an empty host is not loopback. Otherwise the listener serves TLS.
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

// ServerTLS returns the runtime's TLS configuration for a certificate.
func ServerTLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
}

// LoadOrCreateCertificate loads the runtime's certificate and private key
// from two PEM files, or creates a self-signed pair when neither exists.
// The certificate must stay the same across restarts: clients pin it. A
// user may place their own pair at the same paths.
func LoadOrCreateCertificate(certPath, keyPath string) (tls.Certificate, error) {
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
		certPEM, keyPEM, err := generateCertificate(time.Now())
		if err != nil {
			return tls.Certificate{}, err
		}
		// The key goes first: a certificate without its key would be
		// reported as a broken pair on the next start, not replaced.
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

// generateCertificate creates a self-signed ECDSA P-256 certificate.
// Clients identify it by fingerprint, so its names and validity period
// carry no trust; the period is long because replacing the certificate
// means enrolling every client again.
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

// Fingerprint returns the pin of a certificate: "sha256:" and the hex
// SHA-256 of its DER encoding.
func Fingerprint(cert tls.Certificate) (string, error) {
	if len(cert.Certificate) == 0 {
		return "", errors.New("no certificate")
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return fingerprintPrefix + hex.EncodeToString(sum[:]), nil
}

// pinnedTLS returns a client configuration that accepts exactly the
// certificate with the given fingerprint.
func pinnedTLS(fingerprint string) (*tls.Config, error) {
	digits, ok := strings.CutPrefix(fingerprint, fingerprintPrefix)
	want, err := hex.DecodeString(digits)
	if !ok || err != nil || len(want) != sha256.Size {
		return nil, errors.New("certificate fingerprint must be \"sha256:\" and 64 hex digits")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The runtime's certificate is self-signed with no CA to chain to,
		// so the chain and name checks are replaced by a stricter one:
		// VerifyConnection accepts only the enrolled certificate. The
		// handshake still proves that the server holds its private key.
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
