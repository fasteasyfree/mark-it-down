# Deploying Mark It Down behind IIS

The application runs in one of two authentication modes (`authMode` in
`conf/config.json`):

- **`dev`** — a user switcher injects an `X-Dev-User` header. Development
  only: the header can be forged by any client, so never expose a dev-mode
  instance beyond localhost.
- **`iis`** — identity comes from **trusted headers injected by IIS**. This
  is the production mode for IIS deployments.

Both modes refuse to bind to anything other than a localhost address: the
app is designed to sit behind a same-host reverse proxy (IIS Application
Request Routing), never exposed directly.

## Architecture

```
browser ──HTTPS──▶ IIS (Windows Authentication)
                     │  ARR reverse proxy to 127.0.0.1:<port>
                     │  outbound rule injects:
                     │    X-Auth-User:   DOMAIN\username
                     │    X-Auth-Groups: G1;G2;…
                     │    X-Auth-Token:  <shared secret>
                     ▼
              markitdown.exe -config conf\config.json
```

The application trusts `X-Auth-User`/`X-Auth-Groups` **only** when
`X-Auth-Token` matches the configured shared secret. Requests without a
valid token get 401 — a client cannot impersonate a user by setting the
identity headers itself.

## Application configuration (`conf/config.json`)

```json
{
  "listenAddr": "127.0.0.1:8080",
  "authMode": "iis",
  "expectedGroups": {
    "MARKITDOWN\\Admins": "admin",
    "MARKITDOWN\\Editors": "editor",
    "MARKITDOWN\\Viewers": "viewer"
  },
  "iisAuth": {
    "userHeader": "X-Auth-User",
    "groupsHeader": "X-Auth-Groups",
    "sharedSecret": "<at least 16 random characters>",
    "fallbackRole": ""
  }
}
```

- `expectedGroups` maps AD group names to roles. Group matching is
  case-insensitive; when a user presents several mapped groups the
  **strongest** role wins (admin > editor > viewer).
- `iisAuth.sharedSecret` is **required** in iis mode (min. 16 characters).
  Generate one per deployment, e.g. PowerShell:
  `[guid]::NewGuid().ToString("N") + [guid]::NewGuid().ToString("N")`.
- `iisAuth.fallbackRole` (optional) grants `viewer`/`editor`/`admin` to
  users whose groups map to nothing. Leave empty to deny (403).
- `userHeader`/`groupsHeader` default to `X-Auth-User`/`X-Auth-Groups`.

## IIS configuration

1. **Install** URL Rewrite and Application Request Routing (ARR); enable
   server-level proxying in ARR Configuration.
2. **Site**: enable **Windows Authentication** (disable Anonymous) on the
   site that will proxy. Create a second **virtual directory / application**
   (or ARR server rule) reverse-proxying to `http://127.0.0.1:8080`.
3. **Outbound rule** injecting the identity headers into the proxied
   request (Web.config of the proxying site):

```xml
<system.webServer>
  <outboundRules>
    <rule name="MarkItDown identity" preCondition="isReverseProxy">
      <match serverVariable="RESPONSE_X_Auth_User" pattern=".*" />
      <action type="Rewrite" value="{logon_user}" />
    </rule>
    <rule name="MarkItDown groups" preCondition="isReverseProxy">
      <match serverVariable="RESPONSE_X_Auth_Groups" pattern=".*" />
      <action type="Rewrite" value="{IIS_SOME_GROUP_SOURCE}" />
    </rule>
    <rule name="MarkItDown token" preCondition="isReverseProxy">
      <match serverVariable="RESPONSE_X_Auth_Token" pattern=".*" />
      <action type="Rewrite" value="the-shared-secret" />
    </rule>
  </outboundRules>
</system.webServer>
```

Notes:
- `{LOGON_USER}` supplies `DOMAIN\username`.
- Group names: outbound rules cannot enumerate AD groups natively. The
  common pattern is an IIS module or a small front-end handler that reads
  the user's groups (e.g. via `WindowsIdentity.Groups`) and sets
  `X-Auth-Groups` to a semicolon-separated list; alternatively grant the
  proxy service account "read all groups" and resolve in the rule via a
  custom server variable.
- The **token rule must be last** and must only run for the proxied path
  (`preCondition` matching the ARR proxy), so the secret is never emitted
  to browsers.
- Keep the proxy on the same machine (localhost) — the app refuses
  non-localhost binds and the token model assumes a trusted local hop.

## Verifying the deployment

- Direct request to the app port without `X-Auth-Token` → `401`.
- Through IIS as a mapped user → the role chip shows the expected role;
  `/api/management/*` is reachable only for Admins-mapped users.
- Forged `X-Dev-User` headers through the proxy are ignored in iis mode.

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| 401 on every proxied request | Token rule missing/misordered, or secret mismatch (trailing whitespace in config) |
| 403 "no role mapping" | User's groups absent from `X-Auth-Groups` or spelled differently from `expectedGroups` (case-insensitive, but spelling matters) |
| Startup refusal about binding | `listenAddr` is not a localhost address — expected; proxy on the same host instead |