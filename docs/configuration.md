# API to MCP configuration reference

Applies to api-to-mcp v0.2.0. This reference lists the binary's CLI flags,
environment variables, and JSON fields. Client settings for launching the binary
are documented separately below.

**Only the source URL is always required.** Supply it through `--spec-url`,
`OPENAPI_SPEC_URL`, or the config file's `spec_url`. Authentication is required
only when your upstream API or documentation host requires it. Go is not needed
when using a release binary.

The client launches the binary over **stdio**. There is no listening port,
server URL, or separate daemon to start.

## Start with a minimal configuration

For a public API, create `config.json`:

```json
{
  "spec_url": "https://api.example.com/openapi.json"
}
```

For a bearer-protected API with public documentation:

```json
{
  "spec_url": "https://docs.example.com/openapi.json",
  "base_url": "https://api.example.com/v1",
  "auth": {
    "type": "bearer",
    "token_env": "API_TOKEN"
  }
}
```

Here `base_url` is optional if the contract already declares the correct API
server. `auth` and its `type`/`token_env` fields become necessary because this
example API requires a bearer token. `API_TOKEN` is an environment variable name,
not the token value. Set it in the MCP subprocess's environment.

Launch with:

```sh
/absolute/path/to/api-to-mcp --config /absolute/path/to/config.json
```

When run manually, the process waits for MCP messages on stdin. The agent normally
starts it for you. Startup diagnostics appear on stderr.

## CLI flags and application environment variables

| Flag | Environment alternative | Required? | Default / behavior |
| --- | --- | --- | --- |
| `--spec-url URL` | `OPENAPI_SPEC_URL` | **Yes, through any one source** | No default. OpenAPI JSON/YAML URL or a discoverable documentation page URL. Can instead come from JSON `spec_url`. |
| `--config PATH` | None | No | No config file is loaded unless this flag is supplied. The file is JSON, not TOML/YAML. |
| `--base-url URL` | `OPENAPI_BASE_URL` | No | Overrides JSON `base_url`. Otherwise the first top-level OpenAPI `servers` entry is used, with variable defaults. Relative server URLs resolve against the discovered contract URL. With no server entry, the contract origin's `/` is used. |
| `--auth-token TOKEN` | `OPENAPI_AUTH_TOKEN` | No; legacy bearer mode only | Overrides JSON `auth_token`. Sends the same bearer token to API and documentation hosts unless `spec_auth` overrides the latter. Cannot be combined with structured `auth` or nonempty `security_auth`. |
| `--timeout DURATION` | None | No | `30s`. Positive Go duration, such as `500ms`, `30s`, or `2m`. Applies to each outgoing HTTP request, including spec and OAuth token requests; it is not a total discovery deadline. CLI only. |
| `--help` / `-h` | None | No | Prints CLI usage and exits. |

For `spec_url`, `base_url`, and legacy `auth_token`, precedence is:

1. An explicitly supplied CLI flag, even if its value is empty.
2. A nonempty application environment variable from the table above.
3. The corresponding JSON config field.

An empty CLI `--spec-url` therefore fails validation rather than falling back.
Structured auth, TLS, and named credentials are configured through JSON; they do
not have additional dedicated CLI flags or automatic environment-variable names.
Their explicit `*_env` fields choose which variables to read.

The program does not load `.env` files. Unknown CLI flags and unknown JSON fields
are rejected. Do not put `timeout`, `port`, or `transport` in the JSON file;
`--timeout` belongs in the client's command arguments.

## All top-level JSON fields

| Field | JSON type | Required? | Default / scope |
| --- | --- | --- | --- |
| `spec_url` | string | **Yes after CLI/environment overrides** | No default. May be omitted from the file if supplied by CLI/environment. Accepts an absolute HTTP(S) URL; local paths are unsupported. Documentation hash routes such as `#/api` are removed before fetching. |
| `base_url` | string | No | Uses the first top-level spec server or the contract origin as described above. An explicit override must be an absolute HTTP(S) URL without URL credentials or a fragment. |
| `auth` | auth object | Only if your API needs global credentials | Anonymous by default. Applies to every API operation, regardless of its OpenAPI security metadata. |
| `additional_auth` | array of auth objects | No | Empty. Adds more global credentials; may be used by itself or with `auth`. Configured methods cannot target the same header/query/cookie destination. |
| `security_auth` | object mapping scheme names to auth objects | Only when choosing named OpenAPI credentials | Empty. Nonempty maps enable per-operation OpenAPI security selection. Keys must match names in `components.securitySchemes`. Cannot be combined with `auth`, `additional_auth`, or legacy `auth_token`. |
| `spec_auth` | auth object | Only if downloading the contract/docs requires auth | Anonymous by default, except in legacy token mode. Used only on documentation/spec discovery requests, not API calls. One auth object; use `custom` for multiple documentation headers. |
| `tls` | TLS object | Only for API client certificates/private CAs | System server trust and no client certificate. Applies to API requests and their OAuth token requests. |
| `spec_tls` | TLS object | Only for docs client certificates/private CAs | Independent system trust and no client certificate. Applies to documentation/spec requests and their OAuth token requests. Does not inherit `tls`. |
| `auth_token` | string | No; legacy bearer alternative | Empty. Cannot be combined with `auth` or nonempty `security_auth`. May combine with nonconflicting `additional_auth`. Shared documentation/API token unless `spec_auth` is explicitly configured. |

Use a single JSON object with quoted field names, no comments, and no trailing
commas. Empty optional strings generally behave as omitted values; an auth object
that is present must have a valid `type`. Configure only fields applicable to the
selected auth type. There is no automatic credential lookup in Codex/Claude stores.

## Auth objects: required fields by method

The same object shape is used for `auth`, `spec_auth`, each `additional_auth`
entry, and each `security_auth` value.

| `type` | Required fields | Optional fields / conditions |
| --- | --- | --- |
| `none` | `type` | Adds no request credentials. Use `spec_auth: {"type":"none"}` to make documentation public while retaining a legacy API token. |
| `bearer` | `type`; exactly one nonempty `token` or `token_env` | Sends `Authorization: Bearer <token>`. Accepts an existing API access token, including JWT/OIDC access tokens. |
| `basic` | `type`; exactly one nonempty `username` or `username_env` | `password` or `password_env` is optional; omitted means a blank password. Username cannot contain `:`. |
| `api_key` | `type`, `in`, `name`; exactly one nonempty `value` or `value_env` | `in` must be `header`, `query`, or `cookie`. |
| `custom` | `type`; at least one entry across `headers` and `header_env` | Both maps may be used if their header names do not overlap, case-insensitively. Values are full header values. |
| `oauth2` | `type`, `oauth2` object | Required nested fields depend on the grant; see below. |
| `mtls` | `type`; matching client's `cert_file` and `key_file` | Certificate files go in `tls` for API auth or `spec_tls` for documentation auth. Useful for a named OpenAPI `mutualTLS` scheme. TLS certificates may also be configured without an auth object. |

### Every auth-object field

| Field | JSON type | Required when | Default / meaning |
| --- | --- | --- | --- |
| `type` | string | **Whenever an auth object is supplied** | No default. One of the types above; type names are case-insensitive. |
| `token` | string | `bearer`, unless `token_env` is used | Literal token; no `Bearer ` prefix. |
| `token_env` | string | `bearer`, unless `token` is used | Name of the environment variable containing the token. |
| `username` | string | `basic`, unless `username_env` is used | Literal username, including service-account usernames. |
| `username_env` | string | `basic`, unless `username` is used | Environment variable name for the username. |
| `password` | string | Not required by the binary | Literal Basic password; default empty. Your API may require a nonempty password. |
| `password_env` | string | Only when choosing an environment-based Basic password | Environment variable name; if specified, it must exist and be nonempty. |
| `in` | string | `api_key` | Exactly `header`, `query`, or `cookie`. |
| `name` | string | `api_key` | Exact API header, query-parameter, or cookie name. |
| `value` | string | `api_key`, unless `value_env` is used | Literal key/cookie value. |
| `value_env` | string | `api_key`, unless `value` is used | Environment variable name for the key/cookie value. |
| `headers` | object of string values | `custom`, unless `header_env` has entries | Header names mapped to literal full values, for example `{"X-Tenant":"team-a"}`. |
| `header_env` | object of string values | `custom`, unless `headers` has entries | Header names mapped to environment variable names, for example `{"Authorization":"FULL_AUTH_HEADER"}`. |
| `oauth2` | OAuth object | `oauth2` | Token endpoint/client/grant configuration; see next section. |

For each literal/environment pair, choose one nonempty source. Setting both is
an error. Referenced environment variables must be present and nonempty, even for
otherwise optional secrets. Credentials cannot contain CR/LF line breaks.
`"token": "${API_TOKEN}"` is a literal string, not variable expansion; use
`"token_env": "API_TOKEN"` instead. Secrets are read at startup; restart the server
after changing their environment or configuration.

Custom/API-key headers must have valid HTTP names and values. The program rejects
`Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Trailer`, `Upgrade`,
and `Proxy-Authorization` as authentication headers. Two combined methods cannot
both set `Authorization`, even if their auth types differ.

## Every OAuth 2.0 field

These fields are inside an auth object's `oauth2` object.

| Field | JSON type | Required? | Default / conditions |
| --- | --- | --- | --- |
| `grant_type` | string | No | `client_credentials`. Alternative: `refresh_token`. |
| `token_url` | string | **Yes for OAuth** | Absolute HTTPS token endpoint. HTTP is allowed only for `localhost`, `127.0.0.1`, or `::1`. |
| `client_id` | string | **Yes, unless `client_id_env` is used** | Literal nonempty client ID, for either grant. |
| `client_id_env` | string | **Yes, unless `client_id` is used** | Environment variable name containing the client ID. |
| `client_secret` | string | **Client credentials grant, unless `client_secret_env` is used** | Literal client secret. Optional for refresh grants/public clients. |
| `client_secret_env` | string | **Client credentials grant, unless `client_secret` is used** | Environment variable name for the secret. If specified for any grant, it must be set and nonempty. |
| `refresh_token` | string | **Refresh grant: choose exactly one refresh-token source** | Literal refresh token. Not needed for client credentials. |
| `refresh_token_env` | string | **Refresh grant: choose exactly one refresh-token source** | Environment variable name for the refresh token. |
| `refresh_token_file` | string | **Refresh grant: choose exactly one refresh-token source** | File containing the token as plain text. Cannot combine with either other refresh-token source. Rotated tokens are persisted here; the file and its directory must permit replacement. |
| `scopes` | array of strings | No | Empty. Requested scopes for client credentials. Nonempty scopes are rejected for refresh grants. The upstream API may require specific scopes. |
| `audience` | string | No | Empty. Adds an `audience` token-request field for client credentials. Nonempty values are rejected for refresh grants. |
| `auth_style` | string | No | `basic`: client credentials in HTTP Basic auth at the token endpoint. Alternative `body`: credentials in the token request's form. |

Tokens are acquired lazily when a tool needs them, cached, and renewed when they
expire. A successful startup does not prove the OAuth endpoint will accept your
credentials. Refresh-token rotation is kept in memory unless `refresh_token_file`
is used. Use a dedicated file and one server process per file; initial content is
the token, not JSON. On Unix, replacement files use mode 0600. The program does
not perform browser sign-in, authorization-code/PKCE, device-code, or password grants.

### Complete OAuth example

```json
{
  "spec_url": "https://docs.example.com/openapi.json",
  "auth": {
    "type": "oauth2",
    "oauth2": {
      "token_url": "https://identity.example.com/oauth/token",
      "client_id_env": "OAUTH_CLIENT_ID",
      "client_secret_env": "OAUTH_CLIENT_SECRET"
    }
  }
}
```

Only add `scopes`, `audience`, or `auth_style: "body"` if your provider requires
them. See [additional authentication examples](authentication.md) for refresh
tokens, custom headers, API keys, and combined credentials.

## Every TLS field

These fields apply independently inside `tls` and `spec_tls`.

| Field | JSON type | Required? | Default / conditions |
| --- | --- | --- | --- |
| `cert_file` | string | Only for mutual TLS; must be paired with `key_file` | Path to the PEM client certificate/chain. No default client certificate. |
| `key_file` | string | Whenever `cert_file` is set | Path to its PEM private key. Conversely, setting a key also requires a certificate. |
| `ca_file` | string | Only if the upstream certificate needs an additional private CA | Path to PEM CA certificates added to system trust. Independent of the client certificate pair. |

Use absolute paths. Relative config/certificate/token paths resolve from the
process working directory, not the config file's directory. Server-certificate
verification stays enabled, and TLS 1.2 is the minimum. OAuth token requests use
the TLS settings of the auth object's client (`tls` or `spec_tls`).

## Global auth versus named OpenAPI auth

Choose global `auth`/`additional_auth` when the same credentials should be sent to
all routes. Choose nonempty `security_auth` when the spec uses different methods
for different operations or explicitly declares public routes.

```json
{
  "spec_url": "https://api.example.com/openapi.json",
  "security_auth": {
    "ServiceAccount": {
      "type": "basic",
      "username_env": "SERVICE_USER",
      "password_env": "SERVICE_SECRET"
    }
  }
}
```

`ServiceAccount` must be an exact scheme name from this particular spec, not a
fixed product setting. Each protected operation must have at least one fully
configured alternative. Credentials within one requirement are combined (AND);
alternatives are tried in declared order (OR). Public operations receive no
application credentials. TLS client certificates still operate at the connection
level. The upstream API verifies actual permissions/scopes.

Omitting all auth configuration does not obtain credentials from the spec and
does not enforce a login flow. Tool registration can succeed while protected API
calls subsequently return 401/403.

Configuration conflicts that fail startup:

- `auth_token` with `auth` or nonempty `security_auth`. This includes a legacy
  token inherited from `OPENAPI_AUTH_TOKEN`.
- Nonempty `security_auth` with global `auth` or nonempty `additional_auth`.
- Multiple combined methods writing to the same credential destination.
- Missing required credential sources, unset/empty referenced variables, invalid
  auth types, or missing TLS files/pairs.

## Connect the binary to an MCP client

The application config file above and the client's MCP config are separate
files. The application config describes the API. The client config describes how
to start the executable and provide its environment.

### Codex CLI and IDE

In `~/.codex/config.toml`:

```toml
[mcp_servers.my-api]
command = "/absolute/path/to/api-to-mcp"
args = ["--config", "/absolute/path/to/config.json", "--timeout", "30s"]
env_vars = ["API_TOKEN"]
startup_timeout_sec = 60
tool_timeout_sec = 90
```

`command` is required. In this example `args` supplies the application's required
source through a config file. `env_vars` is needed when using `token_env` to
forward an exported token from the environment that starts Codex. Omit it for a
public API, or replace its entries with every variable referenced by your chosen
auth method. Client timeouts are optional and independent of `--timeout`.
See [official Codex MCP configuration](https://learn.chatgpt.com/docs/extend/mcp).

Alternatively register the executable with the CLI, then set any needed
`env_vars` in its TOML entry:

```sh
codex mcp add my-api -- /absolute/path/to/api-to-mcp --config /absolute/path/to/config.json
codex mcp list
```

### Claude Code

Register for your user account:

```sh
claude mcp add --transport stdio --scope user my-api -- /absolute/path/to/api-to-mcp --config /absolute/path/to/config.json
claude mcp get my-api
```

Export referenced auth variables before starting Claude Code. For explicit
forwarding in a project `.mcp.json`:

```json
{
  "mcpServers": {
    "my-api": {
      "type": "stdio",
      "command": "/absolute/path/to/api-to-mcp",
      "args": ["--config", "/absolute/path/to/config.json"],
      "env": {"API_TOKEN": "${API_TOKEN}"}
    }
  }
}
```

Replace all paths and supply `API_TOKEN` in the environment that launches Claude.
Omit `env` for a public API. This `${API_TOKEN}` expansion is a Claude Code feature
in its client config; the application's own JSON uses `token_env` instead.
`--scope user` makes the CLI entry available across projects; `--scope project`
writes project configuration. Inspect the connection with `/mcp`. See
[official Claude Code MCP configuration](https://code.claude.com/docs/en/mcp).

On Windows use an absolute `.exe` path and escape JSON backslashes, for example
`"C:\\Tools\\api-to-mcp.exe"`, or use forward slashes. Restart your client after
changing configuration/environment; the spec is loaded once per server process.

## Fixed behavior and troubleshooting

| Situation | What to check |
| --- | --- |
| `--spec-url is required` | Supply one of CLI `--spec-url`, `OPENAPI_SPEC_URL`, or JSON `spec_url`; ensure no explicit empty CLI override. |
| `invalid configuration JSON or unknown field` | Use the field names above and strict JSON. Do not paste client TOML, the `mcpServers` wrapper, or a `timeout` field into the application config. |
| `environment variable ... is unset or empty` | Forward every referenced variable into the MCP subprocess; exporting in an unrelated terminal is insufficient. |
| `auth_token cannot be combined ...` | Remove the legacy token setting, including inherited `OPENAPI_AUTH_TOKEN`, when using structured auth. |
| No OpenAPI spec found | Use the raw contract URL; consult the [provider compatibility guide](compatibility.md). |
| Tool registration succeeds but calls return 401/403 | Verify credentials, required query arguments, permissions/scopes, and the selected API base/region. |
| Client startup times out | Spec discovery can make several requests. Adjust the MCP client's startup timeout or use a direct spec URL. `--timeout` applies to individual HTTP requests. |

Discovery limits (16 requests, 32 MiB total, 8 MiB per document), response limits
(8 MiB), same-origin discovery, and the no-redirect policy are fixed; no config
options currently change them. There are no built-in retry, route-filter, HTTP
transport, port, or TLS-verification-disable settings. Every declared operation
becomes a tool. stdout carries MCP messages; stderr carries diagnostics. Full
functional limits are in the [README](../README.md#scope).

## Related documentation

[API to MCP overview](../README.md) · [Conversion guide and FAQ](api-to-mcp-guide.md)
