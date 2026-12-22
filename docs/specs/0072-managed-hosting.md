# Managed hosting

**Proposed** · [Managed hosting decision](../adr/0013-managed-hosting.md)

An administrator provisions two personal runtimes on a Linux mini PC without hand-writing service definitions. Callosum reports which services are ready, stopped or failed and can issue a [client invitation](0073-client-onboarding.md) for a selected runtime. The OS starts and supervises each service independently.

Provisioning is explicit. On cancellation or failure, report what was created, issue no invitation and never overwrite existing state. Stopping a service is not deleting its data. Administration does not require access to conversation content through the management interface.

At `52b3228`, the [host](0016-hosted-connectivity.md) serves a checkout, not a person's entire assistant collection. Hosting main conversations independently of the client is a prerequisite for the [Mac experience](0074-multi-runtime-desktop.md), not something service supervision solves.

**Check:** On a disposable Linux host, provision A and B, reboot, then stop A. B remains usable. Verify each service runs unprivileged, cannot read the other's private files or credentials, and rejects the other's client. Interrupt creation of a third service and verify A and B are unchanged.

**Model access:** Use the existing Soma service. After pairing, each person selects **Connect Soma** on their Mac and approves their runtime's device code in Soma using the existing OIDC sign-in. Soma handles identity and provider credentials. The personal runtime obtains and privately stores its own revocable Soma token so it can work while the Mac is offline. The endpoint may be shared; credentials never fall back to a server-wide token. This is separate from Callosum client pairing.

- **Same flow on every computer:** a Mac that runs its own agents connects with `callosum soma connect` or in Settings, without a host. A Mac used only as a client needs no connection and shows no warning. The app remembers the server address, never a credential, and suggests it for the next runtime. Each runtime still needs its own approval.
- **Limited access:** the runtime asks for a token limited to `inference`. It opens the approval page with the code filled in only when that link is exactly the server's own page for that code; otherwise the person types the code. A token with broader access, as older Soma versions issue, is revoked and never saved, and the previous connection stays. If the revocation is not confirmed, the person is told to do it in Soma.
- **Disconnecting** a runtime forgets its connection and revokes only its own token.
- **Older connections** without a scope keep working. Their status says that they have full access.

Axon (`b2a3713`, `docs/configuration.md`) and Crumble (`4b00d6f0`, `apps/docs/content/getting-started/providers.md`) document device sign-in. Callosum implements the same flow against the pinned Soma `d96eef20e169` (`pkg/server/oauth_device.go`).

- **Ownership:** the runtime requests the code, polls and stores the token in its data directory. Paired clients get the code, approval page, expiry, state and account name, never the token or device code. A sign-in outlives the client's connection. Cancelling it, revoking the device that began it or stopping the host ends it without saving anything.
- **Binding:** the token is sent only to the endpoint that issued it. Redirects are not followed, and an approval page on another host is refused.
- **Precedence:** a connection replaces the endpoint and token of the environment and settings files as a pair. Manual configuration applies only while there is no connection. A revoked or damaged connection is reported, never bypassed.
- **Model:** after connecting, a runtime follows the default model and effort of its Soma account. The person can choose others for one runtime, or return to the account default. Either applies to new work and to the next message in assistants' main chats, not to other saved conversations. While Soma does not provide the preferences, the last known ones of that connection apply. [0027](0027-configuration-and-model-selection.md) has the full order.

**Check:** Cancel sign-in before approval and verify no connection is saved. Connect A and B to the same Soma endpoint as different users. Close both clients and restart both runtimes. Verify each can discover its own models. Revoke A's token in Soma: A must request reconnection, B must remain usable and both Macs must remain paired.

**Network:** Use the existing Tailscale network for the first deployment, without a Tailscale dependency in Callosum. Bind each runtime's client listener to the mini PC's Tailscale address on a distinct, stable port. Put the reachable endpoint in the invitation so users need no discovery or manual port entry. Clients connect directly with [pinned TLS and device authentication](0017-remote-clients.md). Tailnet membership alone grants no runtime access.

**Check:** From a paired Mac on the tailnet, reconnect after a server reboot using the original endpoint. Verify an unpaired tailnet client is denied and neither listener accepts connections on the ordinary LAN address. If the Tailscale address is unavailable at boot, report the listener unavailable and retry without binding to all interfaces.

**Initial implementation:** [Linux provisioning](../managed-hosting.md) uses dedicated system accounts, private homes and hardened systemd units. The [two-runtime test](../../cmd/callosum/server_test.go) uses real host processes but substitutes account administration and service supervision. OS isolation and reboot still need verification on Linux. Device sign-in is implemented: [runtime checks](../../internal/runtime/soma_signin_test.go), [paired-client checks](../../internal/hosted/soma_connection_test.go) and [process checks](../../cmd/callosum/hosted_soma_test.go) use a loopback Soma. [Scope](../../internal/runtime/soma_scope_test.go), [account default](../../internal/runtime/soma_account_test.go) and [local command](../../cmd/callosum/soma_test.go) checks use the same fixture. A sign-in with a real Soma account through OIDC, against a Soma version with scopes, still needs a manual check.

Reverse proxy deployment is deferred; terminating TLS at a proxy would change the pinned trust boundary. No shared projects or central account service in this proposal.
