//go:build darwin || linux

package hosted

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

func TestInvitedDevicesAreIndependentAndRevocable(t *testing.T) {
	opts := accessOptions(t)
	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	host := listenHost(t, opts)
	h := serveHarness(t, host, unixClient(opts.SocketPath))
	local := client.New(opts.SocketPath)
	defer local.CloseIdleConnections()

	enroll := func(name string) remote.Enrollment {
		t.Helper()
		invited, err := local.InviteClient(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		invitation, err := remote.ParseInvitation(invited.Invitation)
		if err != nil {
			t.Fatal(err)
		}
		enrollment, err := invitation.Redeem(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return enrollment
	}
	laptop, desktop := enroll("laptop"), enroll("desktop")
	if laptop.Address != host.RemoteAddr() {
		t.Fatalf("enrolled at %q, serving %q", laptop.Address, host.RemoteAddr())
	}
	first := accessClient(t, "https://"+laptop.Address, laptop)
	second := accessClient(t, "https://"+desktop.Address, desktop)
	sub, err := first.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()

	if err := local.RevokeClient(ctx, "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Next(ctx); !client.IsClosed(err, wire.CloseRevoked) {
		t.Fatalf("the revoked device's stream: %v", err)
	}
	if _, err := first.Host(ctx); !client.IsCode(err, wire.CodeRevoked) {
		t.Fatalf("the revoked device: %v", err)
	}
	if _, err := second.Host(ctx); err != nil {
		t.Fatalf("the other device: %v", err)
	}
	if err := h.shutdown(); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationEndsWithItsHost(t *testing.T) {
	opts := accessOptions(t)
	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	h := serveHarness(t, listenHost(t, opts), unixClient(opts.SocketPath))
	local := client.New(opts.SocketPath)
	defer local.CloseIdleConnections()
	invited, err := local.InviteClient(ctx, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := remote.ParseInvitation(invited.Invitation)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.shutdown(); err != nil {
		t.Fatal(err)
	}
	host := listenHost(t, opts)
	serveHarness(t, host, unixClient(opts.SocketPath))
	invitation.Address = host.RemoteAddr() // the restarted host has another free port
	if _, err := invitation.Redeem(ctx); !errors.Is(err, remote.ErrInvitationRefused) {
		t.Fatalf("invitation of an earlier host: %v", err)
	}
}

func TestInvitationNeedsAnAddressADeviceCanReach(t *testing.T) {
	opts := accessOptions(t)
	opts.Remote = &RemoteConfig{Address: "0.0.0.0:0"}
	h := serveHarness(t, listenHost(t, opts), unixClient(opts.SocketPath))
	wantError(t, h.do(http.MethodPost, "/v1/clients/invite", []byte(`{"name":"laptop"}`)), http.StatusConflict, wire.CodeInvalidRequest)
}

func TestNetworkClientsCannotInvite(t *testing.T) {
	opts := accessOptions(t)
	opts.Remote = &RemoteConfig{Address: "127.0.0.1:0"}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	host := listenHost(t, opts)
	serveHarness(t, host, unixClient(opts.SocketPath))
	local := client.New(opts.SocketPath)
	defer local.CloseIdleConnections()
	enrollment, err := local.PairClient(ctx, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	c, err := enrollment.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host.RemoteAddr()+"/v1/clients/invite", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("network invite: HTTP %d", resp.StatusCode)
	}
}
