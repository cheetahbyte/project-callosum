# Managed hosting

**Proposed** · [Managed hosting decision](../adr/0013-managed-hosting.md)

An administrator provisions two personal runtimes on a Linux mini PC without hand-writing service definitions. Callosum reports which services are ready, stopped or failed and can issue a [client invitation](0073-client-onboarding.md) for a selected runtime. The OS starts and supervises each service independently.

Provisioning is explicit. On cancellation or failure, report what was created, issue no invitation and never overwrite existing state. Stopping a service is not deleting its data. Administration does not require access to conversation content through the management interface.

At `52b3228`, the [host](0016-hosted-connectivity.md) serves a checkout, not a person's entire assistant collection. Hosting main conversations independently of the client is a prerequisite for the [Mac experience](0074-multi-runtime-desktop.md), not something service supervision solves.

**Check:** On a disposable Linux host, provision A and B, reboot, then stop A. B remains usable. Verify each service runs unprivileged, cannot read the other's private files or credentials, and rejects the other's client. Interrupt creation of a third service and verify A and B are unchanged.

**Model access:** Use the existing Soma service. After pairing, each person selects **Connect Soma** on their Mac and approves their runtime's device code in Soma using the existing OIDC sign-in. Soma handles identity and provider credentials. The personal runtime obtains and privately stores its own revocable Soma token so it can work while the Mac is offline. The endpoint may be shared; credentials never fall back to a server-wide token. This is separate from Callosum client pairing.

Axon (`b2a3713`, `docs/configuration.md`) and Crumble (`4b00d6f0`, `apps/docs/content/getting-started/providers.md`) document device sign-in. Callosum at `52b3228` accepts a supplied token; interactive enrollment is proposed.

**Check:** Cancel sign-in before approval and verify no connection is saved. Connect A and B to the same Soma endpoint as different users. Close both clients and restart both runtimes. Verify each can discover its own models. Revoke A's token in Soma: A must request reconnection, B must remain usable and both Macs must remain paired.

**Network:** Use the existing Tailscale network for the first deployment, without a Tailscale dependency in Callosum. Bind each runtime's client listener to the mini PC's Tailscale address on a distinct, stable port. Put the reachable endpoint in the invitation so users need no discovery or manual port entry. Clients connect directly with [pinned TLS and device authentication](0017-remote-clients.md). Tailnet membership alone grants no runtime access.

**Check:** From a paired Mac on the tailnet, reconnect after a server reboot using the original endpoint. Verify an unpaired tailnet client is denied and neither listener accepts connections on the ordinary LAN address. If the Tailscale address is unavailable at boot, report the listener unavailable and retry without binding to all interfaces.

**Initial implementation:** [Linux provisioning](../managed-hosting.md) uses dedicated system accounts, private homes and hardened systemd units. The [two-runtime test](../../cmd/callosum/server_test.go) uses real host processes but substitutes account administration and service supervision. OS isolation and reboot still need verification on Linux. For now the operator configures per-user Soma credentials manually; interactive sign-in is pending.

Reverse proxy deployment is deferred; terminating TLS at a proxy would change the pinned trust boundary. No shared projects or central account service in this proposal.
