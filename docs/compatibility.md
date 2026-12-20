# OpenAPI and API documentation to MCP compatibility

This guide describes v0.2.0 and the current source. The v0.1.0 release predates
documentation-page discovery and configurable authentication. Use v0.2.0 or later
for the behavior below.

Compatibility depends on how a site exposes its OpenAPI contract, not just its
branding. A renderer's own OpenAPI support does not guarantee that this server
can discover its contract from the rendered page. The direct-spec fallback in
every row requires a reachable, bundled OpenAPI 3.x JSON/YAML document.

## Provider matrix

**Format support** means the current parser recognizes the listed static pattern;
it is not a guarantee for every deployment. **Direct spec recommended** means no
provider-specific page adapter exists. **Conditional** means a generic link or
conventional spec location may work, depending on the site.

| Provider / renderer | Page discovery | Recognized format or limitation | Recommended input |
| --- | --- | --- | --- |
| [Swagger UI](https://swagger.io/docs/open-source-tools/swagger-ui/usage/configuration/) | Format support; covered by local fixtures | Literal `url`/`configUrl`, JSON config `urls` arrays, or a JSON `spec` object. No JavaScript execution. Multiple specs are not merged; discovery uses the first loadable contract. | Page URL for these formats; otherwise the selected API's raw spec URL. |
| [Redoc CE / Redocly](https://redocly.com/docs/redoc/deployment/html) | Format support; Redoc CE attribute covered by a local fixture | `<redoc spec-url="...">` is recognized. React props and proprietary hosted portal state are not provider-specific adapters. | Redoc CE page URL, or the downloadable spec URL. |
| [Scalar](https://github.com/scalar/scalar/tree/main/packages/api-reference) | Format support inferred from parser; not independently tested on a live Scalar site | `data-url` attributes and literal JavaScript `url` settings match existing discovery patterns. Dynamically constructed sources and registry navigation are not interpreted. | Page exposing those static patterns, or raw spec URL. |
| [RapiDoc](https://rapidocweb.com/examples.html) | Format support inferred from parser; no dedicated live-site test | Static `spec-url` attributes match the same generic attribute parser used for Redoc. Runtime `loadSpec` calls are not executed. | Page with a same-origin OpenAPI 3.x `spec-url`, or raw spec URL. |
| [Stoplight / Elements](https://stoplight.io/getting-started-with-stoplight) | Direct spec recommended | No dedicated workspace or Elements `apiDescriptionUrl` adapter. Generic downloadable spec links can still work. | Export a bundled OpenAPI contract, host it at a reachable URL, and supply that URL. |
| [ReadMe](https://docs.readme.com/main/docs/openapi) | Conditional; no dedicated provider adapter | Generic detectable download links can work when present and accessible. Download permissions, endpoint formats, and portal configuration vary. | The actual raw spec download URL; do not assume every project exposes public `/openapi.json`. |
| [Mintlify](https://www.mintlify.com/docs/api-playground/openapi-setup) | Direct spec recommended; Mixpanel overview failed a live check | Nested Mintlify navigation/hydration metadata is not parsed. A generic static spec link or conventional endpoint may still work. | Published raw OpenAPI URL or the publisher's raw repository file. |
| [GitBook](https://gitbook.com/docs/guides/api-documentation/document-your-api-in-gitbook-in-5-simple-steps) | Conditional; no dedicated provider adapter | Generic downloadable spec links can work. Managed reference blocks and private specification storage are not accessed through a GitBook-specific adapter. | Reachable OpenAPI source/download URL. |
| [Postman](https://learning.postman.com/latest-v-12/docs/getting-started/importing-and-exporting/exporting-data) | Collection/portal import unsupported | Postman Collection JSON is a different format from OpenAPI. Collection variables, scripts, and authentication helpers are not executed. | Obtain or convert to OpenAPI 3.x, then host the bundled contract. |
| Docusaurus, MkDocs, and custom HTML/SPAs | Conditional; generic SPA fallback covered by a local fixture | Detectable spec links, supported attributes/scripts, or conventional spec endpoints. No framework-specific navigation parsing or prose extraction. | Page with a discoverable contract, or raw spec URL. |

The provider links describe their formats and export capabilities. Support
statuses are assessments of this repository's parser, not provider certifications.

## Checked examples

Live checks were performed on December 19, 2026, without invoking upstream API
operations. Route counts may change as publishers update their contracts.

| Input | Discovery result | Authentication / execution status |
| --- | --- | --- |
| [DeployMate documentation](https://docs.deploymate.info/#/api) | Found `/openapi.json` and registered 25 tools. | Configure your deployment's API base and credentials. No authenticated API calls were tested. |
| [Mixpanel Query API overview](https://docs.mixpanel.com/reference/query-api) | Page discovery failed. | Use the raw contract below. This is a Mintlify discovery limitation. |
| [Mixpanel raw Query API contract](https://raw.githubusercontent.com/mixpanel/docs/main/openapi/query.openapi.yaml) | Registered 19 tools. The built binary also loaded it with Basic auth configured. | Basic service-account support is implemented; real authenticated API calls were not tested. |

A Mixpanel configuration using environment variables:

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

Choose your project's regional API base and provide required parameters such as
`project_id`. See [authentication configuration](authentication.md) for all
implemented methods and separate credentials for private documentation.

## Shared requirements and limits

- Supply HTTP(S) URLs. Local files are not accepted as `spec_url`; publish or
  serve an exported contract and use its URL. Hash routes such as `#/api` are
  removed before fetching.
- OpenAPI 3.x JSON/YAML is accepted. Convert Swagger 2.0 and Postman Collections;
  GraphQL, AsyncAPI, Markdown, `llms.txt`, and prose pages are not API contracts
  supported by this loader.
- Bundle external `$ref` documents into the contract. Internal references,
  including recursive schemas, are supported.
- Discovered resources must share the original documentation URL's scheme and
  host. Cross-origin links are skipped. Supply a cross-origin spec URL directly
  when needed, with appropriate `spec_auth` settings for that origin.
- Redirects are not followed. Use the final URL rather than a redirecting share
  link. Browser SSO and JavaScript authentication flows are not automated.
- Discovery tries at most 16 URLs, reads at most 32 MiB total and 8 MiB per
  document, and considers up to four script sources per parsed HTML page.
- Only static strings and embedded JSON patterns are parsed. JavaScript is read
  as text, never executed. No LLM calls or installed-agent credentials are used.
- The first loadable contract supplies the tools; overview pages containing
  several specifications do not create a merged tool catalog.
- Discovering the contract is separate from executing operations. Request
  serialization, media types, authentication, API permissions, and regional base
  URLs must also match the upstream API. See the [README scope](../README.md#scope).

## When a page does not work

1. Locate its OpenAPI download link or ask the API owner for the raw contract URL.
2. If exporting, choose OpenAPI 3.x and bundle external references. Host the result
   at a URL reachable from the machine running the MCP binary.
3. Set that URL as `spec_url`. Use `spec_auth` for private contract downloads,
   `auth` or `security_auth` for API requests, and `base_url` when the declared
   server does not match your deployment.
4. Restart the MCP client/server to reload the contract. Check stderr for parser
   errors and the number of registered tools. Tool listing validates discovery;
   it does not prove that authenticated API execution succeeds.

## Related documentation

[API to MCP overview](../README.md) · [Conversion guide and FAQ](api-to-mcp-guide.md)
