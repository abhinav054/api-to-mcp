# How to convert a REST API to an MCP server with OpenAPI

[api-to-mcp](../README.md) is an API to MCP converter written in Go. It loads an
OpenAPI 3.x contract and exposes its operations as Model Context Protocol tools.
An MCP client launches the converter locally over stdio; the converter sends HTTP
requests to the upstream API when the assistant invokes a tool.

## When is an API to MCP converter useful?

Use it when you already have a REST API and want an assistant to call its
operations without implementing each MCP tool by hand. For example, an internal
inventory API can expose a `getInventory` operation for stock lookups. Tool names,
descriptions, and argument schemas come from the API contract, so clear OpenAPI
operation summaries and parameter descriptions help the assistant choose tools.

## 1. Find your OpenAPI specification

Use a reachable URL such as `https://api.example.com/openapi.json` or
`https://api.example.com/openapi.yaml`. These are placeholder URLs; substitute
your API's published contract. Bundle external schema references into the document.

A Swagger UI or Redoc page can also work when it exposes its OpenAPI source in a
supported format. The converter reads HTML and selected scripts as text; it does
not execute JavaScript. If discovery fails, supply the raw spec URL. See the
[provider compatibility matrix](compatibility.md) for specific limitations.

## 2. Configure the API connection

Download the appropriate binary from
[GitHub Releases](https://github.com/abhinav054/api-to-mcp/releases/latest).
Create a local configuration file:

```json
{
  "spec_url": "https://api.example.com/openapi.json",
  "base_url": "https://api.example.com/v1",
  "auth": {
    "type": "bearer",
    "token_env": "API_TOKEN"
  }
}
```

Replace both URLs and set `API_TOKEN` in the client process environment. Omit
`auth` for a public API. The optional `base_url` overrides the contract's API
server. Keep credentials out of your repository. Documentation access can use
separate `spec_auth` credentials. See [authentication examples](authentication.md).

## 3. Connect your MCP client

Configure the client to run `/absolute/path/to/api-to-mcp` with arguments
`--config /absolute/path/to/config.json`. Follow the
[client setup instructions](../README.md#connect-to-codex-and-claude-code) for
Codex and Claude Code, including environment forwarding. Restart the client,
inspect its MCP tool list, and confirm the expected operations appear.

## 4. Understand the generated tool calls

An OpenAPI operation with `operationId: getInventory` and a required path
parameter `sku` becomes a tool named `getInventory`. Its arguments look like:

```json
{
  "path": {
    "sku": "ITEM-123"
  }
}
```

The server validates arguments, substitutes the path value, and sends the request
to the configured API. Results include HTTP status, content type, and response
body. Query parameters, headers, cookies, and request bodies use their own input
groups. See [tool mapping](../README.md#tool-mapping) for supported formats.

## Frequently asked questions

### Is OpenAPI to MCP the same as generating server source code?

This project creates MCP tools at startup from an OpenAPI document. It runs as a
server binary; it does not output a generated MCP server codebase. Restart it
after updating the contract to refresh the tool list.

### Can I convert Swagger to MCP?

Swagger UI pages backed by discoverable OpenAPI 3.x documents can work. Swagger
2.0 documents are unsupported and must be converted to OpenAPI 3.x first.

### Can I convert any API documentation page to MCP?

The page must expose a machine-readable OpenAPI 3.x contract in a supported
pattern. Prose-only documentation, Postman Collections, and dynamically computed
schemas are not supported inputs. Cross-origin spec links require supplying the
spec URL directly.

### Does the converter need an AI API key?

No LLM is used for discovery or conversion. Upstream API credentials are still
required when the API requires authentication.

### Does it host a remote HTTP MCP endpoint?

The current transport is stdin/stdout. Your MCP client launches the process;
there is no listening port or hosted HTTP MCP endpoint.

### Can it expose only read operations?

All declared operations are exposed. Prepare a contract containing only the
operations you intend to make available, and use appropriately scoped API
credentials.

### Do users need Go installed?

Release binaries do not require Go or another language runtime. Building from
source requires the Go version specified in [go.mod](../go.mod).

## Reference documentation

- [Installation and client setup](../README.md)
- [CLI flags, environment variables, and JSON settings](configuration.md)
- [API keys, OAuth, Basic auth, bearer tokens, and TLS](authentication.md)
- [Swagger UI, Redoc, and other documentation providers](compatibility.md)
