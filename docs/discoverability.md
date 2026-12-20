# Repository search visibility

The README and conversion guide describe the actual API to MCP workflow, supported
inputs, client setup, and limitations. These files can be published with the
repository; local changes alone do not update search results.

## GitHub repository settings

For maintainers with repository settings access:

- Ensure the repository is public if it is intended for public discovery.
- Set the About description to: `API to MCP converter in Go. Turn OpenAPI 3.x REST APIs and supported API documentation into MCP tools for Codex and Claude Code. Standalone binaries with configurable authentication.`
- Add relevant topics: `mcp`, `model-context-protocol`, `openapi`, `openapi3`,
  `api-to-mcp`, `openapi-to-mcp`, `rest-api`, `mcp-server`, `golang`, `codex`,
  `claude-code`, `swagger`.
- Publish releases with working binary assets and clear release notes.
- Link to the repository from relevant project documentation and genuine usage
  examples so users and crawlers can discover it.

## Indexing and measurement

Search engines decide whether and when to index public GitHub pages. You cannot
set GitHub's page metadata, canonical tags, robots rules, or domain verification
from this repository's Markdown files. Putting a `robots.txt` or sitemap at the
repository root does not configure github.com's crawler behavior.

If you later publish documentation on a domain you control, verify that property
in Google Search Console, check URL indexing, and submit its sitemap. Use actual
search impressions, queries, clicks, and repository traffic to assess progress.
Do not treat a single search result check as proof of an indexing problem.

Google's guidance says standard SEO practices also apply to its AI search
features. Clear, accurate content and useful links help discovery; rankings,
citations, and traffic are not guaranteed. Special AI text files are not required
for Google Search.

References: [Google SEO starter guide](https://developers.google.com/search/docs/fundamentals/seo-starter-guide)
and [Google AI search guidance](https://developers.google.com/search/docs/fundamentals/ai-optimization-guide).
