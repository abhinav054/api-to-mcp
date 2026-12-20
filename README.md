# API to MCP Converter — OpenAPI to MCP Server in Go

**api-to-mcp converts an OpenAPI 3.x API into a Model Context Protocol (MCP)
server for AI assistants.** Give it an OpenAPI JSON/YAML URL or a supported API
documentation page, and it exposes the API's HTTP operations as MCP tools over
stdin/stdout. Connect existing REST APIs to Codex or Claude Code without writing
a separate MCP server for each API.

This Go command-line tool uses the official
[Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk) and
[kin-openapi](https://github.com/getkin/kin-openapi). Standalone binaries are
available for Linux, macOS, and Windows; Go is only required to build from source.

## What can you convert to MCP?

| Input or capability | Support |
| --- | --- |
| OpenAPI to MCP | OpenAPI 3.x JSON and YAML documents at reachable URLs |
| REST API to MCP | APIs described by a bundled OpenAPI 3.x contract |
| Swagger UI to MCP | Discoverable OpenAPI 3.x sources; Swagger 2.0 needs conversion first |
| API documentation to MCP | Supported static spec links and embedded contracts; see [compatibility](docs/compatibility.md) |
| MCP clients | stdio configuration examples for Codex and Claude Code |
| API authentication | Bearer tokens, Basic auth, API keys, OAuth 2.0, custom headers, and mutual TLS |

The converter reads the API contract, creates tool names and input schemas, and
forwards tool calls to your API. It does not generate routes from prose or run
an LLM to guess how an API works. Every declared operation is exposed, including
writes and deletes; use a spec containing only operations you want agents to call.

## Quick start: convert an OpenAPI API to MCP

1. [Download a release binary](https://github.com/abhinav054/api-to-mcp/releases/latest)
   for your operating system and make it executable on Linux/macOS.
2. Obtain a reachable OpenAPI 3.x JSON or YAML URL for your API.
3. Configure your MCP client to launch the binary with that URL:

```json
{
  "mcpServers": {
    "my-api": {
      "command": "/absolute/path/to/api-to-mcp",
      "args": ["--spec-url", "https://api.example.com/openapi.json"]
    }
  }
}
```

This is a Claude Code `.mcp.json` example; replace the executable path and example
URL with your own. The client starts the server automatically. For authenticated
APIs, use the [configuration reference](docs/configuration.md).

**Documentation:** [API to MCP walkthrough and FAQ](docs/api-to-mcp-guide.md) ·
[Configuration](docs/configuration.md) · [Authentication](docs/authentication.md) ·
[Documentation compatibility](docs/compatibility.md)

## Install

### Standalone binaries (no Go required)

Download the binary for your operating system and CPU from
[GitHub Releases](https://github.com/abhinav054/api-to-mcp/releases/latest).
AMD64 is for Intel/AMD computers; ARM64 is for Apple Silicon and other ARM64
computers. macOS downloads use the name `darwin`.

For example, install the Linux AMD64 binary:

```sh
curl -fL https://github.com/abhinav054/api-to-mcp/releases/latest/download/api-to-mcp_linux_amd64 -o api-to-mcp
chmod +x api-to-mcp
./api-to-mcp --help
```

On macOS, download `api-to-mcp_darwin_arm64` for Apple Silicon or
`api-to-mcp_darwin_amd64` for Intel, rename it to `api-to-mcp`, and run
`chmod +x api-to-mcp`. On Windows, download the matching `.exe` file and rename
it to `api-to-mcp.exe`. These binaries are unsigned; follow your organization's
policy if the operating system requests approval to run them.

Use the binary's absolute path in the Codex or Claude Code commands below.
No Go toolchain or other runtime is needed. The release also includes
`config.example.json` and `SHA256SUMS` for the binaries. Download the checksum
file alongside your binary; on Linux, before renaming the binary, verify with:

```sh
sha256sum --ignore-missing -c SHA256SUMS
```

## Connect to Codex and Claude Code

Start with the [complete configuration reference](docs/configuration.md) for
minimal working examples and every CLI flag, environment variable, JSON field,
required/optional condition, default, and authentication/TLS setting.

Copy `config.example.json` to an absolute location such as
`/home/you/.config/api-to-mcp/config.json`, then set your real spec URL, API base
URL, and authentication settings. The example reads a bearer token from
`API_TOKEN`; export that variable before starting your client. Both clients can use the same file. Keep it private
(`chmod 600 /home/you/.config/api-to-mcp/config.json` on Linux/macOS).

Replace the executable and config paths below with your absolute paths.

### Codex CLI and IDE

```sh
codex mcp add my-api -- /absolute/path/to/api-to-mcp \
  --config /absolute/path/to/config.json
codex mcp list
```

Alternatively, add this to `~/.codex/config.toml`:

```toml
[mcp_servers.my-api]
command = "/absolute/path/to/api-to-mcp"
args = ["--config", "/absolute/path/to/config.json"]
startup_timeout_sec = 60
```

Codex CLI and the IDE extension share this configuration. Restart your Codex
session after adding the server. See the
[official Codex MCP documentation](https://learn.chatgpt.com/docs/extend/mcp).

### Claude Code

```sh
claude mcp add --transport stdio --scope user my-api -- \
  /absolute/path/to/api-to-mcp --config /absolute/path/to/config.json
claude mcp get my-api
```

Open `/mcp` in Claude Code to inspect the connection. `--scope user` makes the
server available across projects; use `--scope project` to create a project
`.mcp.json` instead. See the
[official Claude Code MCP documentation](https://code.claude.com/docs/en/mcp).

A project `.mcp.json` can also contain:

```json
{
  "mcpServers": {
    "my-api": {
      "type": "stdio",
      "command": "/absolute/path/to/api-to-mcp",
      "args": ["--config", "/absolute/path/to/config.json"]
    }
  }
}
```

### Environment-based configuration

Instead of a config file, launch with `--spec-url` and `--base-url`, and provide
`OPENAPI_AUTH_TOKEN` in the client process environment. Codex supports forwarding
it with `env_vars = ["OPENAPI_AUTH_TOKEN"]` in the server's TOML table. Claude
Code subprocesses inherit the environment of the Claude process. Restart the
client after changing its environment.

The source URL can identify an OpenAPI document or an HTML documentation page.
`--base-url` overrides the API server URL. If omitted, the first top-level
`servers` entry is used, with variable defaults substituted; relative URLs resolve
against the spec URL. Without a servers entry, the spec origin is used.
Structured `auth` applies only to API calls; `spec_auth` authenticates spec and
documentation requests separately. Legacy `auth_token` retains its shared-token
behavior for compatibility.

Alternatively, use `--config /path/to/config.json` (legacy bearer configuration):

```json
{
  "spec_url": "https://example.com/openapi.yaml",
  "base_url": "https://example.com/api/v1",
  "auth_token": "your-token"
}
```

Precedence: command-line flags, environment variables, then config file values.
Keep files containing real tokens out of version control. Prefer environment
variables over command-line tokens, which can appear in process listings.

| Flag | Environment | Purpose |
| --- | --- | --- |
| `--spec-url` | `OPENAPI_SPEC_URL` | Required OpenAPI or documentation page URL |
| `--base-url` | `OPENAPI_BASE_URL` | Optional API base override |
| `--auth-token` | `OPENAPI_AUTH_TOKEN` | Optional bearer token |
| `--config` | — | Optional JSON configuration file |
| `--timeout` | — | Per-request timeout, default `30s` |

The binary reserves stdout for MCP protocol messages and writes diagnostics to
stderr. It fetches the spec once at startup; restart to refresh tools. Ctrl-C or
SIGTERM shuts down the server.

## Authentication

Configure authentication in your JSON config file. Credentials can be literal
values or environment references, and are never included in MCP tool definitions.

| Method | Configuration |
| --- | --- |
| Anonymous | `auth.type: "none"` or omit auth |
| Bearer / supplied OAuth, OIDC, JWT access tokens | `auth.type: "bearer"` |
| HTTP Basic / service accounts | `auth.type: "basic"` |
| API keys in headers, query parameters, or cookies | `auth.type: "api_key"` |
| Custom authorization schemes and header sets | `auth.type: "custom"` |
| OAuth 2.0 client credentials | `auth.type: "oauth2"` |
| OAuth 2.0 refresh token with renewal | `auth.type: "oauth2"`, `grant_type: "refresh_token"` |
| Mutual TLS and custom trust roots | `tls.cert_file`, `tls.key_file`, `tls.ca_file` |

Use `additional_auth` to combine methods, or `security_auth` to match credentials
to OpenAPI scheme names and honor per-operation AND/OR requirements and public
operations. `spec_auth` and `spec_tls` keep documentation credentials separate
from API credentials. Existing `--auth-token` and `OPENAPI_AUTH_TOKEN` still work.

See [authentication examples and limitations](docs/authentication.md), including
a Mixpanel service-account configuration.

## Documentation pages

See the [documentation provider compatibility guide](docs/compatibility.md) for
Swagger UI, Redoc, Scalar, RapiDoc, Stoplight, ReadMe, Mintlify, GitBook, Postman,
and custom sites, including tested examples, discovery limits, and direct-spec
fallbacks.

Use the same `--spec-url` flag or `spec_url` config field for documentation URLs:

```sh
./bin/api-to-mcp --spec-url 'https://docs.deploymate.info/#/api' \
  --base-url 'https://YOUR_DEPLOYMATE_HOST/apis/v1'
```

Provide `OPENAPI_AUTH_TOKEN` through your MCP client's environment, or use the
`auth_token` config field, for authenticated API calls. Replace the API base
with your actual DeployMate host. This page publishes `openapi.json`; discovery
loads its 25 operations without an LLM, browser automation, or installed-agent
credentials. Existing direct JSON/YAML URLs continue to work.

Discovery supports:

- OpenAPI download links and Redoc `spec-url` attributes.
- Swagger UI `url`/`configUrl` settings, including `urls` arrays in JSON configs.
- Embedded JSON OpenAPI documents and JSON `spec` objects in Swagger UI scripts.
- Conventional `openapi.json`, `openapi.yaml`, `openapi.yml`, `swagger.json`, and
  `/v3/api-docs` locations for single-page documentation apps.
- Spec URLs in up to four same-origin JavaScript bundles, read as text.

The loader removes hash routes such as `#/api`, resolves relative URLs, and uses
the discovered spec's location when resolving its server URL. It fetches at most
16 URLs and 32 MiB in total, with an 8 MiB per-document limit. Discovered URLs
must have the same scheme and host as the supplied URL; redirects are not
followed. For a spec hosted on another origin, supply its URL directly.

JavaScript is never executed. Prose-only reference pages and dynamically computed
schemas are not converted into guessed routes; discovery returns an actionable
error if no machine-readable contract is found. No LLM fallback or access to
Codex/Claude credentials is needed or implemented.

## Tool mapping

- Names come from `operationId`, falling back to method plus path. Invalid name
  characters are replaced with underscores; collisions receive numeric suffixes.
- Descriptions combine operation summary, description, method, and path.
- Inputs use `path`, `query`, `header`, `cookie`, and `body` groups. Types, required
  fields, enums, bounds, descriptions, compositions, and internal schema references
  come from the spec. Operation parameters override matching path-level parameters.
- Arguments are validated before an HTTP request is sent. Recursive models work.
- JSON, URL-encoded forms, multipart forms, and plain-text bodies are supported.
  Other media types use string bodies. If multiple media types are declared, JSON
  is preferred, followed by URL-encoded forms, multipart, text, then `+json` types.
- Multipart fields with OpenAPI `format: binary` take base64-encoded file contents;
  generated filenames are `<field>.bin`. Arrays produce repeated form fields.
- Path values are URL-escaped. Query arrays and objects support `form`,
  `deepObject`, `spaceDelimited`, and `pipeDelimited`; headers and path parameters
  support `simple` serialization.
- Results contain the HTTP status, content type, and body (decoded JSON when
  possible). HTTP 3xx–5xx and validation/network errors produce MCP tool errors.

For an operation `getPet` with a required `id` and optional `tags` query array:

```json
{
  "name": "getPet",
  "arguments": {
    "path": {"id": "123"},
    "query": {"tags": ["cat", "available"]}
  }
}
```

For an operation accepting a JSON body:

```json
{
  "name": "createPet",
  "arguments": {"body": {"name": "Kitty"}}
}
```

## Scope

OpenAPI 3.x only; Swagger 2.0 must first be converted. External `$ref` documents
are disabled; bundle them into the main document. Spec and response bodies are
limited to 8 MiB. Redirects are not followed, so credentials are never forwarded
to a redirect destination. Authentication supports the configured methods listed
above; provider-specific signing and interactive browser sign-in are not
implemented. Path/operation-level `servers` overrides are ignored in favor
of the configured base or top-level server. Parameter `content` definitions and
matrix/label serialization are rejected at startup with an operation-specific
error. Multipart encoding overrides and custom upload filenames are not supported.
Binary HTTP responses are returned as text, so this server is intended primarily
for JSON/text APIs. Only connect specs and APIs whose operations you intend agents
to invoke: all declared operations, including writes and deletes, are exposed.

## Verify

```sh
go test -race ./...
go vet ./...
```

Integration tests use a local HTTP API and an MCP client to verify discovery,
authentication, request forwarding, recursive schemas, invalid arguments, base
URL overrides, HTTP errors, and redirect handling. Documentation discovery tests
cover SPA pages, linked/embedded specs, Swagger/Redoc configuration, relative
URLs, cross-origin restrictions, and request limits. Authentication tests cover
all supported methods, combined/named credentials, OAuth caching and refresh
rotation, secret isolation, invalid settings, and mutual TLS/server trust.

## Distribution builds

```sh
make dist
```

Builds standalone binaries for Linux, macOS, and Windows on AMD64 and ARM64 into
`dist/`, plus `dist/SHA256SUMS`. Recipients do not need Go: rename the matching
binary to `api-to-mcp` (or `api-to-mcp.exe` on Windows), make it executable on
Linux/macOS, place it on their `PATH`, and use the client configuration above.
The binaries use `CGO_ENABLED=0` and require no C runtime installation.

## Install from source (Go required)

Requires Go 1.26.12 or later (Go's automatic toolchain download is supported).

```sh
go install github.com/abhinav054/api-to-mcp@latest
```

The executable is named `api-to-mcp` and is installed in `GOBIN`, or
`$(go env GOPATH)/bin` when `GOBIN` is unset. Add that directory to `PATH`, or use
its absolute path in your MCP client configuration. For a private repository,
configure GitHub credentials and `GOPRIVATE=github.com/abhinav054/api-to-mcp` first.

To build or install from a checkout:

```sh
make build    # bin/api-to-mcp
make install  # installs into Go's bin directory
```

Without Make, use `go build -trimpath -o bin/api-to-mcp .` or `go install .`.
On Windows the executable has the `.exe` extension.
