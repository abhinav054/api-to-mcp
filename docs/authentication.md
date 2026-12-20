# API to MCP authentication

For every field's required/optional status, defaults, and client setup, see the
[configuration reference](configuration.md). The examples below focus on choosing
and combining authentication methods.

Use a JSON configuration file with `--config /absolute/path/to/config.json`.
`auth` applies to every API operation. Omit it, or set `{"type":"none"}`, for
anonymous requests. `spec_auth` applies only when fetching the specification or
same-origin documentation resources. Both use the same configuration shape.

Secrets may be provided inline (`token`, `password`, `value`, `client_secret`,
`refresh_token`) or through a corresponding `_env` field. Do not set both forms.
Environment references must be set and nonempty when the binary starts. Export
these variables before launching Codex/Claude and configure the client to forward
them to its MCP subprocess. For Codex, add the variable names to the server's
`env_vars` list. Keep secrets in user configuration, outside version control.

## Bearer, JWT, and existing OAuth/OIDC tokens

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {"type": "bearer", "token_env": "API_TOKEN"}
}
```

The token is sent as `Authorization: Bearer <token>`. JWTs and OIDC access tokens
can be supplied this way; this server does not mint or sign JWTs. Use an API access
token intended for the upstream API, not an OIDC ID token.

## HTTP Basic and service accounts

```json
{
  "spec_url": "https://raw.githubusercontent.com/mixpanel/docs/main/openapi/query.openapi.yaml",
  "base_url": "https://mixpanel.com/api/query",
  "auth": {
    "type": "basic",
    "username_env": "MIXPANEL_USERNAME",
    "password_env": "MIXPANEL_SECRET"
  }
}
```

This supports Mixpanel service accounts. Provide `project_id` in tool arguments
where required by the spec. Choose the appropriate regional API base for your
project. The docs/spec host receives no service-account credentials. Mixpanel's
Mintlify overview page still requires a direct spec URL; adding authentication
does not add Mintlify page discovery.

Basic authentication accepts `username`/`username_env` and
`password`/`password_env`. A blank password is permitted for APIs that use an API
key as the username. Use HTTPS for upstream requests.

## API keys and session cookies

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {
    "type": "api_key",
    "in": "header",
    "name": "X-API-Key",
    "value_env": "API_KEY"
  }
}
```

Change `in` to `query` or `cookie` and set the API's expected `name` for those
locations. A cookie key can carry an existing session cookie; interactive login
and automatic session renewal are not performed. Configured values replace
conflicting values supplied through tool arguments. Query keys are URL-encoded;
be aware that upstream request logs may record URL credentials.

## Custom authorization headers

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {
    "type": "custom",
    "headers": {"X-Tenant": "my-tenant"},
    "header_env": {"Authorization": "FULL_AUTHORIZATION_HEADER"}
  }
}
```

For example, the environment value could be `Token <secret>` for a non-Bearer
scheme. Duplicate/conflicting header destinations, invalid header names/values,
and transport/proxy headers are rejected.

## OAuth 2.0 client credentials

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {
    "type": "oauth2",
    "oauth2": {
      "grant_type": "client_credentials",
      "token_url": "https://identity.example.com/oauth/token",
      "client_id_env": "OAUTH_CLIENT_ID",
      "client_secret_env": "OAUTH_CLIENT_SECRET",
      "scopes": ["api.read"],
      "audience": "https://api.example.com",
      "auth_style": "basic"
    }
  }
}
```

`grant_type` defaults to `client_credentials`. `auth_style` defaults to `basic`
(client credentials in HTTP Basic auth); `body` sends them in the token request's
form fields. Omit `audience` when your provider does not use it. Tokens are fetched
lazily, cached safely across concurrent calls, and reacquired when expired. Token
requests use the API TLS configuration, request timeout, and redirect policy.
Errors omit provider response bodies and secrets. Token URLs require HTTPS,
except loopback HTTP endpoints for local development.

The implementation uses Go's established `golang.org/x/oauth2` library. It does
not send API Authorization headers to the token endpoint or automatically retry
API operations after a 401, avoiding accidental replay of writes.

## OAuth 2.0 refresh token

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {
    "type": "oauth2",
    "oauth2": {
      "grant_type": "refresh_token",
      "token_url": "https://identity.example.com/oauth/token",
      "client_id_env": "OAUTH_CLIENT_ID",
      "client_secret_env": "OAUTH_CLIENT_SECRET",
      "refresh_token_env": "OAUTH_REFRESH_TOKEN"
    }
  }
}
```

Obtain the refresh token through your provider's sign-in process. The server
exchanges it for an access token and renews expired access tokens. For providers
that rotate refresh tokens, replace `refresh_token_env` with
`"refresh_token_file": "/absolute/path/to/refresh-token"`. Initialize that file
with the token as plain text. Rotated tokens are atomically saved to that explicit
path with mode 0600, so restarts read the latest value. Use a dedicated writable
file; do not point it at an agent credential store. Share it with only one server
process. Without a token file, rotations remain in memory and restarting may
require obtaining a new grant.
`client_secret` is optional for public clients. Scopes and audience overrides on
refresh grants are rejected rather than silently ignored.

Interactive authorization-code/PKCE and device-code sign-in, password grants,
SAML/SSO browser sessions, and credential discovery from installed agents are not
implemented. Supply access/refresh tokens obtained outside this process instead.

## Combine authentication methods

```json
{
  "spec_url": "https://example.com/openapi.json",
  "auth": {"type": "bearer", "token_env": "API_TOKEN"},
  "additional_auth": [
    {"type": "api_key", "in": "header", "name": "X-API-Key", "value_env": "API_KEY"}
  ]
}
```

Use multiple `additional_auth` entries for multiple API keys. Two methods cannot
write the same header/query/cookie destination. TLS client certificates may also
be combined with these methods.

## OpenAPI security-scheme names

```json
{
  "spec_url": "https://example.com/openapi.json",
  "security_auth": {
    "ServiceAccount": {
      "type": "basic",
      "username_env": "SERVICE_USER",
      "password_env": "SERVICE_SECRET"
    },
    "ApiKey": {
      "type": "api_key",
      "in": "header",
      "name": "X-API-Key",
      "value_env": "API_KEY"
    }
  }
}
```

Keys must match `components.securitySchemes` names. The server checks each
operation's security requirements (falling back to document-level requirements),
selects the first fully configured OR alternative, and combines credentials for
AND requirements. An empty security requirement permits anonymous access, and
`security: []` sends no application credentials. Missing or mismatched configured
credentials fail startup with the operation name. The upstream API remains
responsible for verifying scopes and permissions.

Named credentials support OpenAPI API-key, Basic, bearer, OAuth2, and
OpenID Connect scheme declarations. For OIDC, provide an already-issued bearer
access token or configure the provider's OAuth token endpoint explicitly; no
identity-provider discovery or browser flow is performed. For a named OpenAPI `mutualTLS` scheme, use `{"type":"mtls"}` and configure
`tls.cert_file`/`tls.key_file`; certificate requirements are enforced by the upstream TLS server.

Do not combine `security_auth` with global `auth` or `additional_auth`. Global
methods deliberately apply to every operation, regardless of OpenAPI security
metadata; use named credentials to honor public-operation overrides.

## Documentation authentication and compatibility

```json
{
  "spec_url": "https://docs.example.com/openapi.json",
  "base_url": "https://api.example.com",
  "spec_auth": {"type": "api_key", "in": "header", "name": "X-Docs-Key", "value_env": "DOCS_KEY"},
  "auth": {"type": "bearer", "token_env": "API_TOKEN"}
}
```

API and documentation clients have independent credentials and TLS settings.
Redirects are never followed. Discovery stays on the documentation origin.

Legacy `auth_token`, `--auth-token`, and `OPENAPI_AUTH_TOKEN` continue to send a
bearer token to both documentation and API hosts, unless `spec_auth` is explicitly
set (use `{"type":"none"}` for public docs). Legacy tokens cannot be combined
with `auth` or `security_auth`. Unset `OPENAPI_AUTH_TOKEN` before using structured
authentication if it was exported in an earlier setup.

## Mutual TLS and custom certificate authorities

```json
{
  "spec_url": "https://docs.example.com/openapi.json",
  "base_url": "https://api.example.com",
  "tls": {
    "cert_file": "/absolute/path/client-cert.pem",
    "key_file": "/absolute/path/client-key.pem",
    "ca_file": "/absolute/path/private-ca.pem"
  }
}
```

`cert_file` and `key_file` must be supplied together. `ca_file` is optional and
adds trust roots to the system certificate pool. `spec_tls` accepts the same
fields for the documentation host. Certificate verification stays enabled, and
TLS 1.2 is the minimum. Use absolute file paths because MCP clients may start the
binary in different working directories. Private keys are read only for TLS;
no credential store or agent authentication files are inspected.

## Provider-specific authentication

This covers configurable HTTP credentials and OAuth token management, not every
possible proprietary protocol. HTTP Digest, NTLM/Kerberos, AWS SigV4, MAC/HMAC
request signing, signed JWT client assertions, DPoP, and custom challenge-response
flows require provider-specific adapters and are not implemented. A fixed custom
header cannot substitute for a signature that must be computed per request.

## Related documentation

[API to MCP overview](../README.md) · [Conversion guide and FAQ](api-to-mcp-guide.md)
