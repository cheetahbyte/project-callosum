# Soma device enrollment

Source review of `~/Developer/soma` at `dc44711507c2fa59be9de5b280f73e6e18f97c2c`. Citations are relative to that checkout.

## Device flow

1. Start with `POST /oauth/device` (form or JSON), passing `client_id`, optional `label`, and optional `scope`. Initiation needs no browser session. Soma returns a private `device_code`, a displayable `user_code`, `verification_uri`, and `verification_uri_complete` (the same URL with the user code prefilled). The grant lives in memory for 10 minutes; the advertised poll interval is 2 seconds. (`pkg/server/multi.go:116–118`, `pkg/server/oauth_device.go:80–105,131–213`, `pkg/server/oauth.go:16–24,58–82`)
2. Open the complete URL or enter the code at the plain URL. GET only previews the request. After browser sign-in, Soma shows the code, device label, program, and access level; an explicit same-origin POST with `user_code` approves the grant for the signed-in account. `soma serve` configures team OIDC or single-user `SOMA_TOKEN` browser sign-in. (`pkg/server/oauth_device.go:53–77,216–254`, `pkg/server/oauth_device.html:26–56`, `pkg/server/oauth.go:86–109`, `cmd/soma/serve.go:53–85`)
3. Poll `POST /oauth/token` with `grant_type=urn:ietf:params:oauth:grant-type:device_code`, the original `client_id`, and `device_code`. HTTP 400 `authorization_pending` means keep waiting; an expired grant returns `expired_token` if still present, or `invalid_grant` if already pruned. Success consumes the grant and returns `access_token`, `token_type: Bearer`, `token_id`, `user`, `client`, and `scope` if set. The device-issued token does not expire; no refresh token is returned. Soma persists its hash in the account's `tokens.json`. (`pkg/server/oauth_token.go:22–67,115–165`, `pkg/server/oauth.go:143–155`, `pkg/server/tokens.go:96–102,164–192`)

## Permissions and revocation

- **Omitting `scope` grants full access to the account's API**, including usage and token management. The only explicit device scope is `inference`; other nonempty values return `invalid_scope`. (`pkg/server/oauth_device.go:144–167`, `pkg/server/tokens.go:376–385`, `pkg/server/account_test.go:234–245`)
- **`inference` is an allowlist:** `GET /v1/{whoami,upstreams,info,preferences}`, `POST /v1/{info,stream,abort,endrun}`, `PUT /v1/blobs/{…}`, and `DELETE /v1/tokens/{own token_id}`. Other API routes return 403, including usage, limits, artifacts, preference writes, and listing, minting, or revoking other tokens. A bearer token cannot approve a browser enrollment or act as a browser session. (`pkg/server/tokens.go:376–405`, `pkg/server/multi.go:155–163`, `pkg/server/account_test.go:175–219`)
- **Revoke one device:** send `DELETE /v1/tokens/{token_id}` with that device's bearer token, or use `DELETE /dashboard/api/tokens/{id}` with the signed-in account's same-origin browser session. The browser can list token metadata (not secrets) via `GET /dashboard/api/tokens`. Successful revocation returns 204 and records `revokedAt`; later requests using that token get 401, while other devices remain connected. (`pkg/server/dashboard.go:24–29`, `pkg/server/account.go:18–66`, `pkg/server/tokens.go:50–59,70–93,208–241,487–509`, `pkg/server/multi.go:139–158`, `pkg/server/account_test.go:221–231`)

## Transport constraint

At the same revision, `cmd/soma/serve.go:93–116` passes both the TCP listener and optional tailnet listener (port 80) to `http.Server.Serve`. Neither establishes a client TLS identity for the handler. `pkg/client/client.go` builds its own HTTP client in `newClient`. Callosum `7e5a4a3`, `internal/hosted/access.go:61–70`, accepts configured TLS files as well as generated ones: that certificate is not guaranteed unique per Runtime. Use it to authenticate pairing, not as the inference key.
