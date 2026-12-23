package inference

import (
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	somaclient "github.com/cheetahbyte/soma/pkg/client"
)

// Identity authenticates to Soma with a registered key instead of a bearer
// token (ADR 0016). Signer must be a protected, non-exportable platform
// key a trusted embedder supplies; this
// package never reads or writes key material. Requests with an Identity
// carry no bearer token and follow no redirect.
type Identity struct {
	Signer crypto.Signer
	// Roots verify Soma's server certificate; nil uses the system roots.
	Roots *x509.CertPool
	// RequestSigning opts into HTTPS message signatures instead of mTLS.
	RequestSigning bool

	once sync.Once
	cert tls.Certificate
	err  error
}

// Thumbprint names the public key of s the way Soma does: "sha256:" and the
// lowercase hex SHA-256 digest of its DER SubjectPublicKeyInfo.
func Thumbprint(s crypto.Signer) (string, error) {
	if s == nil {
		return "", errors.New("no signing key")
	}
	der, err := x509.MarshalPKIXPublicKey(s.Public())
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// certificate returns a self-signed leaf that only carries the public key:
// Soma pins the key, not names or issuers.
func (id *Identity) certificate() (tls.Certificate, error) {
	id.once.Do(func() {
		if id.Signer == nil {
			id.err = errors.New("no signing key")
			return
		}
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
		if err != nil {
			id.err = err
			return
		}
		now := time.Now()
		leaf := &x509.Certificate{
			SerialNumber: serial, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(100 * 365 * 24 * time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, id.Signer.Public(), id.Signer)
		if err != nil {
			id.err = err
			return
		}
		id.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: id.Signer}
	})
	return id.cert, id.err
}

// transport uses only the chosen proof. Direct mTLS stays on its own
// fresh TLS 1.3 connection, with no proxy or session resumption.
func (id *Identity) transport(endpoint string) (http.RoundTripper, error) {
	if id.RequestSigning {
		if err := CheckRequestSigningEndpoint(endpoint); err != nil {
			return nil, err
		}
		return somaclient.NewSigningTransport(&http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS13, RootCAs: id.Roots, SessionTicketsDisabled: true,
			},
			ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true,
		}, strings.TrimRight(endpoint, "/"), id.Signer)
	}
	cert, err := id.certificate()
	if err != nil {
		return nil, err
	}
	return &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: id.Roots,
			Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true,
		},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}, nil
}

// httpClient returns the client for requests of cfg: with an Identity, one
// bound to it; otherwise the default transport. Neither follows redirects.
func httpClient(cfg Config) (*http.Client, error) {
	c := noRedirects()
	if cfg.Identity != nil {
		t, err := cfg.Identity.transport(cfg.Endpoint)
		if err != nil {
			return nil, err
		}
		c.Transport = t
	}
	return c, nil
}

// checkIdentityEndpoint requires HTTPS for both kinds of key authentication.
func checkIdentityEndpoint(raw string) error {
	if err := checkEndpoint(raw); err != nil {
		return err
	}
	if u, _ := url.Parse(raw); !strings.EqualFold(u.Scheme, "https") {
		return &InputError{Field: "endpoint", Message: "a registered Soma key needs an https endpoint"}
	}
	return nil
}

// CheckRequestSigningEndpoint requires the public HTTPS origin configured in Soma.
func CheckRequestSigningEndpoint(endpoint string) error {
	if err := checkIdentityEndpoint(endpoint); err != nil {
		return err
	}
	u, _ := url.Parse(endpoint)
	if strings.Contains(endpoint, "#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return &InputError{Field: "endpoint", Message: "Soma request signing needs an https origin without a path"}
	}
	return nil
}
