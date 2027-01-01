package computer

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ProtocolVersion   = 1
	MaxFrameBytes     = 1 << 20
	PreAuthFrameBytes = 16 << 10
	PreAuthTimeout    = 10 * time.Second
	WriteTimeout      = 10 * time.Second
)

// Frame types. The direction is Computer to Runtime (C>R) or the reverse.
const (
	TypePair     = "pair"     // C>R first frame: PairingID, Secret
	TypePaired   = "paired"   // R>C: ComputerID; the connection then closes
	TypeHello    = "hello"    // C>R first frame: Protocol, Capabilities
	TypeWelcome  = "welcome"  // R>C: ComputerID
	TypeOp       = "op"       // R>C: ID, Capability, Workspace, Args
	TypeProgress = "progress" // C>R: ID, Message
	TypeCancel   = "cancel"   // R>C: ID
	TypeOutcome  = "outcome"  // C>R: ID, Status (ok or failed or cancelled), Result or Error
	TypePing     = "ping"     // either direction
	TypePong     = "pong"     // reply to ping
	TypeError    = "error"    // either direction: Error; the sender then closes
)

const (
	CapList     = "fs.list"
	CapRead     = "fs.read"
	CapEdit     = "fs.edit"
	CapShell    = "process.shell"
	CapTransfer = "fs.transfer"
	CapFile     = "fs.file"
	CapDesktop  = "desktop.control"
)

const (
	StatusOK           = "ok"
	StatusFailed       = "failed"
	StatusCancelled    = "cancelled"
	StatusDenied       = "denied"
	StatusDisconnected = "disconnected"
	StatusInterrupted  = "interrupted"
)

const ErrNotPaired = "not paired"

const ErrProtocol = "protocol version not supported"

type Capability struct {
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	ReadOnly  bool   `json:"read_only"`
}

type Frame struct {
	Type         string          `json:"type"`
	Protocol     int             `json:"protocol,omitempty"`
	PairingID    string          `json:"pairing_id,omitempty"`
	Secret       string          `json:"secret,omitempty"`
	ComputerID   string          `json:"computer_id,omitempty"`
	Capabilities []Capability    `json:"capabilities,omitempty"`
	ID           string          `json:"id,omitempty"`
	Capability   string          `json:"capability,omitempty"`
	Workspace    string          `json:"workspace,omitempty"`
	Args         json.RawMessage `json:"args,omitempty"`
	Message      string          `json:"message,omitempty"`
	Status       string          `json:"status,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Error        string          `json:"error,omitempty"`
}

var ErrFrameTooLarge = errors.New("computer: frame too large")

// Conn frames newline-delimited JSON over a connection. Write is safe for
// concurrent use; Read must be called from one goroutine.
type Conn struct {
	c   net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

func NewConn(c net.Conn) *Conn {
	return &Conn{c: c, r: bufio.NewReaderSize(c, 32<<10)}
}

func (c *Conn) Read(limit int) (Frame, error) {
	var line []byte
	for {
		part, err := c.r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return Frame{}, ErrFrameTooLarge
		}
		line = append(line, part...)
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return Frame{}, err
		}
	}
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return Frame{}, errors.New("computer: malformed frame")
	}
	if f.Type == "" {
		return Frame{}, errors.New("computer: frame without type")
	}
	return f, nil
}

func (c *Conn) Write(f Frame) error {
	b, err := json.Marshal(f) //nolint:gosec // G117: the pairing secret is sent on purpose, only after the Runtime's pinned key is verified.
	if err != nil {
		return err
	}
	if len(b)+1 > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	b = append(b, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err = c.c.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil {
		return err
	}
	_, err = c.c.Write(b)
	return err
}

func (c *Conn) SetReadDeadline(t time.Time) error { return c.c.SetReadDeadline(t) }

func (c *Conn) Close() error { return c.c.Close() }

type Identity struct {
	Cert        tls.Certificate
	Fingerprint string
}

const (
	keyFile  = "identity.key"
	certFile = "identity.crt"
)

func LoadOrCreateIdentity(dir, name string) (Identity, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Identity{}, err
	}
	keyPath, certPath := filepath.Join(dir, keyFile), filepath.Join(dir, certFile)
	if _, err := os.Stat(keyPath); errors.Is(err, os.ErrNotExist) {
		if err := createIdentity(keyPath, certPath, name); err != nil {
			return Identity{}, err
		}
	}
	return loadIdentity(certPath, keyPath)
}

func loadIdentity(certPath, keyPath string) (Identity, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return Identity{}, fmt.Errorf("computer: load identity: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return Identity{}, fmt.Errorf("computer: load identity: %w", err)
	}
	cert.Leaf = leaf
	return Identity{Cert: cert, Fingerprint: Fingerprint(leaf)}, nil
}

func createIdentity(keyPath, certPath, name string) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(100, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return os.WriteFile(keyPath, keyPEM, 0o600)
}

func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func PeerFingerprint(cs tls.ConnectionState) (string, error) {
	if len(cs.PeerCertificates) == 0 {
		return "", errors.New("computer: peer presented no certificate")
	}
	return Fingerprint(cs.PeerCertificates[0]), nil
}

func SameSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// ServerTLS is the Runtime's listener configuration: TLS 1.3 and a mandatory
// client certificate. The caller must then check PeerFingerprint against its
// paired Computers; this configuration alone authorizes nobody.
func ServerTLS(id Identity) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{id.Cert},
		ClientAuth:   tls.RequireAnyClientCert,
	}
}

func ClientTLS(id Identity, runtimeFingerprint string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{id.Cert},
		InsecureSkipVerify: true, //nolint:gosec // G402: public key pinning in VerifyConnection replaces CA verification.
		VerifyConnection: func(cs tls.ConnectionState) error {
			got, err := PeerFingerprint(cs)
			if err != nil {
				return err
			}
			if !SameSecret(got, runtimeFingerprint) {
				return errors.New("computer: runtime fingerprint does not match the pairing")
			}
			return nil
		},
	}
}

type PairingToken struct {
	Addr        string `json:"addr"`
	Fingerprint string `json:"fingerprint"`
	PairingID   string `json:"pairing_id"`
	Secret      string `json:"secret"`
}

const tokenPrefix = "callosum-pair-1." //nolint:gosec // G101: a format label, not a credential.

func (t PairingToken) Encode() string {
	b, err := json.Marshal(t) //nolint:gosec // G117: the token exists to carry the single-use pairing secret to the operator.
	if err != nil {
		panic(err)
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func ParsePairingToken(s string) (PairingToken, error) {
	bad := errors.New("computer: invalid pairing token")
	body, ok := strings.CutPrefix(strings.TrimSpace(s), tokenPrefix)
	if !ok {
		return PairingToken{}, bad
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return PairingToken{}, bad
	}
	var t PairingToken
	if err := json.Unmarshal(raw, &t); err != nil {
		return PairingToken{}, bad
	}
	if t.Addr == "" || t.Fingerprint == "" || t.PairingID == "" || t.Secret == "" {
		return PairingToken{}, bad
	}
	return t, nil
}

func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func NewID(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func requiresConfirmation(name string) bool {
	return name == CapEdit || name == CapShell || name == CapTransfer || name == CapDesktop
}
