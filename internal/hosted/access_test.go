//go:build darwin || linux

package hosted

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

func accessOptions(t *testing.T) Options {
	t.Helper()
	return Options{SocketPath: filepath.Join(shortDir(t), "h.sock"), Run: func(context.Context, string, inference.Observer) (inference.Result, error) {
		t.Error("unexpected run")
		return inference.Result{}, nil
	}}
}

func TestSocketAdminControlsLivePairedClients(t *testing.T) {
	opts := accessOptions(t)
	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	host := listenHost(t, opts)
	h := serveHarness(t, host, unixClient(opts.SocketPath))
	pair := func(name string) remote.Enrollment {
		t.Helper()
		r := h.do(http.MethodPost, "/v1/clients", []byte(`{"name":"`+name+`"}`))
		if r.status != http.StatusCreated || r.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("pair: status %d, headers %v", r.status, r.header)
		}
		return decode[remote.Enrollment](t, r)
	}
	browser, messenger := pair("browser"), pair("messenger")
	base := "https://" + host.RemoteAddr()
	first := accessClient(t, base, browser)
	second := accessClient(t, base, messenger)
	local := client.New(opts.SocketPath)
	defer local.CloseIdleConnections()
	info, err := local.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if remoteInfo, remoteErr := first.Host(ctx); remoteErr != nil || remoteInfo != info {
		t.Fatalf("TLS host = %+v, %v; socket = %+v", remoteInfo, remoteErr, info)
	}
	if host.PrepareUpdate(true) {
		t.Fatal("paired host accepted an automatic restart")
	}
	if pending, readErr := first.Host(ctx); readErr != nil || !pending.UpdatePending || !pending.ManualRestart || pending.Version == "" || pending.InstanceID != info.InstanceID {
		t.Fatalf("paired host update: %+v, %v", pending, readErr)
	}
	host.PrepareUpdate(false)
	sub, err := first.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	assertNetworkHasNoAdmin(ctx, t, base, browser)

	if r := h.do(http.MethodPost, "/v1/clients/revoke", []byte(`{"name":"browser"}`)); r.status != http.StatusOK {
		t.Fatalf("revoke: HTTP %d", r.status)
	}
	if _, err := sub.Next(ctx); !client.IsClosed(err, wire.CloseRevoked) {
		t.Fatalf("subscription should close as revoked: %v", err)
	}
	if _, err := first.Host(ctx); !client.IsCode(err, wire.CodeRevoked) {
		t.Fatalf("revoked credential reached the host: %v", err)
	}
	if _, err := second.Host(ctx); err != nil {
		t.Fatalf("other client disconnected: %v", err)
	}
	assertCredentialList(t, h, browser, messenger)

	if err := h.shutdown(); err != nil {
		t.Fatal(err)
	}
	host = listenHost(t, opts)
	h = serveHarness(t, host, unixClient(opts.SocketPath))
	restartedBase := "https://" + host.RemoteAddr()
	if _, err := accessClient(t, restartedBase, messenger).Host(ctx); err != nil {
		t.Fatalf("pin or credential changed on restart: %v", err)
	}
	if _, err := accessClient(t, restartedBase, browser).Host(ctx); !client.IsCode(err, wire.CodeRevoked) {
		t.Fatalf("revocation did not survive restart: %v", err)
	}
	assertCredentialList(t, h, browser, messenger)
}

func accessClient(t *testing.T, base string, enrollment remote.Enrollment) *client.Client {
	t.Helper()
	c, err := client.NewRemote(base, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func assertCredentialList(t *testing.T, h *harness, browser, messenger remote.Enrollment) {
	t.Helper()
	r := h.do(http.MethodGet, "/v1/clients", nil)
	if r.status != http.StatusOK {
		t.Fatalf("list: HTTP %d", r.status)
	}
	list := decode[[]remote.Credential](t, r)
	if len(list) != 2 || list[0].Name != browser.Name || !list[0].Revoked() || list[1].Name != messenger.Name || list[1].Revoked() {
		t.Fatalf("clients: %+v", list)
	}
	for _, secret := range []string{browser.Token, messenger.Token, "verifier"} {
		if bytes.Contains(r.body, []byte(secret)) {
			t.Fatal("list leaked credential material")
		}
	}
}

func assertNetworkHasNoAdmin(ctx context.Context, t *testing.T, base string, enrollment remote.Enrollment) {
	t.Helper()
	c, err := enrollment.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/v1/clients"}, {http.MethodPost, "/v1/clients"}, {http.MethodPost, "/v1/clients/revoke"},
	} {
		req, err := http.NewRequestWithContext(ctx, route.method, base+route.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("network %s %s: HTTP %d", route.method, route.path, r.StatusCode)
		}
	}
}

func TestExplicitRemoteListenerAlongsideSocket(t *testing.T) {
	opts := accessOptions(t)
	local := listenHost(t, opts)
	if local.RemoteAddr() != "" {
		t.Fatal("socket-only host opened a network listener")
	}
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	entries, readErr := os.ReadDir(filepath.Dir(opts.SocketPath))
	if readErr != nil || len(entries) != 1 || entries[0].Name() != "h.sock.lock" {
		t.Fatalf("socket-only state: %v, %v", entries, readErr)
	}

	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	host := listenHost(t, opts)
	h := serveHarness(t, host, unixClient(opts.SocketPath))
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	if _, err := client.New(opts.SocketPath).Host(ctx); err != nil {
		t.Fatal(err)
	}
	addr := host.RemoteAddr()
	var d net.Dialer
	conn, dialErr := d.DialContext(ctx, "tcp", addr)
	if dialErr != nil {
		t.Fatal(dialErr)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
	}
	tlsConn := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}) //nolint:gosec // Probe authentication without any credentials.
	defer func() { _ = tlsConn.Close() }()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := tlsConn.Write([]byte("GET /v1/host HTTP/1.1\r\nHost: loopback\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(tlsConn), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unpaired status = %d", res.StatusCode)
	}
	if err := h.shutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DialContext(ctx, "tcp", addr); err == nil {
		t.Fatal("TCP listener survived shutdown")
	}
}
