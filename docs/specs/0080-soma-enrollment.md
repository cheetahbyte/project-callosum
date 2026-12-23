# Use my Soma account

**Proposed** · [ADR 0016](../adr/0016-soma-enrollment.md) · [#21](https://github.com/cheetahbyte/project-callosum/issues/21)

A person can authorize a personal Runtime without signing in again. Pairing a Computer, adding a Client, or connecting an assistant never grants model access. No shared machine account, automatic discovery or promotion.

## Behavior and acceptance

1. **Bootstrap.** Sign in once on Mac and explicitly enable approvals. Decline and ordinary sign-in still works. Approve a home server separately through Soma. An inference-only device or either authority attempting to grant authority without a browser is refused.
2. **Pair.** Redeem a host invitation. Skip and verify no Soma request. Choose **Use my Soma account**; confirm trusted issuer, account, target name and fingerprint and inference-only access. Show waiting, expiry, cancel and connected account. A second user on the same machine gets no access. Restart both hosts with approvers offline and discover models independently. Verify no bearer is returned or stored and no private key appears in the Runtime home.
3. **Provision (follow-up [#22](https://github.com/cheetahbyte/project-callosum/issues/22)).** With Mac off, create two ephemeral Runtimes from explicit server jobs. Each gets a distinct expiring credential. A reused job, another key, expired job, unrecognized host or arbitrary paired Client gets none. Destroy one without cleanup; verify expiry and uninterrupted sibling inference.
4. **Revoke.** Inspect the issuer's connected apps by authority and runtime. Revoke a child, then one authority during another registration. Only requests committed before their respective cutoff survive. Other children and the second authority still work. Disconnect is separate from unpairing.
5. **Resist substitution.** Swap grants between hosts, copy the certificate and entire Runtime home to another machine, replay a completion or code, change issuer, redirect to a recording server, omit scope or request broader access. No unauthorized registration, inference or outbound request to a supplied issuer. Agent shell cannot read authority secrets or trigger approval.
6. **Recover.** Cancel, remove initiating Client, stop host, restart Soma, lose completion response or fail local storage. No late installation; show expiry, retry or explicit reconciliation as appropriate. Preserve previous account. Old peers, absent authority and unsupported isolation offer **Connect Soma** using trusted settings; never open a peer's suggested URL automatically or downgrade a pending approval.
