package hosted

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// RemoteConfig explicitly enables a pinned TLS listener alongside the Unix socket.
type RemoteConfig struct {
	// Address is a TCP host:port. The host must be explicit.
	Address string
	// CertPath and KeyPath, when set, select an existing PEM pair by
	// absolute path. Otherwise a private pair is kept beside the socket.
	CertPath, KeyPath string
}

// RemoteAddr returns the bound network address, or empty for a socket-only host.
func (h *Host) RemoteAddr() string {
	if h.access == nil {
		return ""
	}
	return h.access.listener.Addr().String()
}

type remoteAccess struct {
	listener    *remote.Listener
	registry    *remote.Registry
	fingerprint string
}

func openRemoteAccess(socket string, cfg RemoteConfig) (*remoteAccess, error) {
	host, port, err := net.SplitHostPort(cfg.Address)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("remote access requires an explicit host:port")
	}
	cert, err := cfg.certificate(socket)
	if err != nil {
		return nil, err
	}
	fingerprint, err := remote.Fingerprint(cert)
	if err != nil {
		return nil, err
	}
	registry, err := remote.Open(socket + ".clients.json")
	if err != nil {
		return nil, fmt.Errorf("load remote client registry: %w", err)
	}
	ln, err := remote.Listen(context.Background(), cfg.Address, remote.ServerTLS(cert))
	if err != nil {
		return nil, fmt.Errorf("bind remote TLS listener: %w", err)
	}
	return &remoteAccess{listener: ln, registry: registry, fingerprint: fingerprint}, nil
}

func (cfg RemoteConfig) certificate(socket string) (tls.Certificate, error) {
	if cfg.CertPath == "" && cfg.KeyPath == "" {
		return remote.LoadOrCreateCertificate(socket+".tls.crt", socket+".tls.key")
	}
	if !filepath.IsAbs(cfg.CertPath) || !filepath.IsAbs(cfg.KeyPath) {
		return tls.Certificate{}, errors.New("remote certificate and key require two absolute PEM paths")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertPath, cfg.KeyPath)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load configured remote certificate and key: %w", err)
	}
	return cert, nil
}

// serveAccess starts the optional transport. A nil channel is never ready.
func (h *Host) serveAccess(ctx context.Context) <-chan error {
	if h.access == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- h.ServeRemote(ctx, h.access.listener, RemoteOptions{Registry: h.access.registry}) }()
	return done
}
