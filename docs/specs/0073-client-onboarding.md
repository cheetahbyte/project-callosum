# Invite a client to a personal runtime

**Proposed** · #13 · [Personal runtimes](../adr/0012-personal-runtimes.md)

The administrator gives each person an invitation for their own runtime over a trusted channel. On Mac, opening it identifies the destination and asks before connecting. The invitation supplies the direct endpoint, certificate fingerprint and a short-lived single-use secret. Never put secrets in request URLs or logs.

The Mac verifies the endpoint before sending the secret, enrolls as a named device and keeps its individual credential in Keychain. Cancel before redemption without enrolling. If redemption has an uncertain outcome, show how to inspect and revoke the device before issuing a fresh invitation. A client invitation never exposes this Mac as a Computer.

At `52b3228`, [remote clients](0017-remote-clients.md) already have pinned transport and individual revocation (`internal/hosted/remote_test.go`). The invitation replaces manual transfer of a lasting credential, not ongoing authentication. No central login or gateway.

**Check:** Pair two Macs with separate invitations. Reject expired and replayed invitations. A mismatched certificate receives no secret. Revoke one Mac mid-reply: its stream closes, it cannot reconnect and the second Mac sees the completed reply.

**CLI:** [Operator commands](0017-remote-clients.md#operator-access) issue one opaque invitation for secure transfer. The host operator can replace a pending invitation or revoke an enrolled client and issue a new invitation under a fresh device name. See [process checks](../../cmd/callosum/device_test.go).

**Open:** whether an already paired client may invite additional devices.
