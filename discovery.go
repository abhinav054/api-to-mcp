package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"golang.org/x/net/html"
)

const maxDiscoveryRequests = 16
const maxDiscoveryBytes = 32 << 20

type discoveryCandidate struct {
	location *url.URL
	script   bool
}

type documentDiscovery struct {
	ctx                  context.Context
	origin               *url.URL
	auth                 requestAuth
	client               *http.Client
	queue                []discoveryCandidate
	seen                 map[string]bool
	requests, totalBytes int
}

// loadDocument accepts a spec URL or a documentation page. Discovery never
// executes JavaScript, reads local credentials, or invents API operations.
func loadDocument(ctx context.Context, source, token string, client *http.Client) (*openapi3.T, *url.URL, error) {
	auth := requestAuth{}
	if token != "" {
		var err error
		auth, err = compileAuth(ctx, AuthConfig{Type: "bearer", Token: token}, client)
		if err != nil {
			return nil, nil, err
		}
	}
	return loadDocumentWithAuth(ctx, source, auth, client)
}

func loadDocumentWithAuth(ctx context.Context, source string, auth requestAuth, client *http.Client) (*openapi3.T, *url.URL, error) {
	parsed, err := url.Parse(source)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid source URL")
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	origin, err := httpURL(parsed.String())
	if err != nil {
		return nil, nil, err
	}
	boundedClient := *client
	boundedClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	d := &documentDiscovery{ctx: ctx, origin: origin, auth: auth, client: &boundedClient, seen: map[string]bool{}}
	d.enqueue(origin, origin.String(), false)
	for len(d.queue) > 0 && d.requests < maxDiscoveryRequests {
		candidate := d.queue[0]
		d.queue = d.queue[1:]
		data, contentType, err := d.fetch(candidate.location)
		if err != nil {
			if d.requests == 1 {
				return nil, nil, err
			}
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			if d.totalBytes > maxDiscoveryBytes {
				return nil, nil, err
			}
			continue
		}
		if candidate.script {
			// JavaScript strings are interpreted relative to the containing page,
			// matching the URL passed to fetch/SwaggerUIBundle in the browser.
			d.scriptReferences(origin, data)
			if doc := parseEmbeddedSpec(ctx, data, origin); doc != nil {
				return doc, origin, nil
			}
			continue
		}
		trimmed := bytes.TrimSpace(data)
		isHTML := strings.Contains(strings.ToLower(contentType), "text/html") || bytes.HasPrefix(trimmed, []byte("<"))
		if !isHTML {
			loader := openapi3.NewLoader()
			loader.Context = ctx
			doc, parseErr := loader.LoadFromDataWithPath(data, candidate.location)
			if parseErr == nil && strings.HasPrefix(doc.OpenAPI, "3.") && doc.Paths != nil {
				return doc, candidate.location, nil
			}
			// Swagger UI configUrl may refer to a JSON config rather than a spec.
			var config map[string]any
			if json.Unmarshal(data, &config) == nil {
				if version, ok := config["openapi"].(string); ok && strings.HasPrefix(version, "3.") && parseErr != nil {
					return nil, nil, fmt.Errorf("parse OpenAPI: %w", parseErr)
				}
				if _, swagger := config["swagger"]; swagger {
					return nil, nil, fmt.Errorf("Swagger 2.0 must be converted to OpenAPI 3.x")
				}
				d.configReferences(candidate.location, config)
			}
			if d.requests == 1 && len(d.queue) == 0 {
				return nil, nil, fmt.Errorf("source is not an OpenAPI 3.x document or an API documentation page")
			}
			continue
		}
		doc, err := html.Parse(bytes.NewReader(data))
		if err != nil {
			return nil, nil, fmt.Errorf("parse documentation HTML: %w", err)
		}
		var embedded *openapi3.T
		var scripts []string
		var visit func(*html.Node)
		visit = func(node *html.Node) {
			if node.Type == html.ElementNode {
				attrs := map[string]string{}
				for _, a := range node.Attr {
					attrs[a.Key] = a.Val
				}
				for _, attr := range []string{"spec-url", "specurl", "data-spec-url", "data-openapi-url", "data-url"} {
					if value := attrs[attr]; value != "" {
						d.enqueue(candidate.location, value, false)
					}
				}
				if (node.Data == "a" || node.Data == "link") && specReference(attrs["href"]) {
					d.enqueue(candidate.location, attrs["href"], false)
				}
				if node.Data == "script" {
					if src := attrs["src"]; src != "" {
						scripts = append(scripts, src)
					} else {
						var text strings.Builder
						for child := node.FirstChild; child != nil; child = child.NextSibling {
							if child.Type == html.TextNode {
								text.WriteString(child.Data)
							}
						}
						d.scriptReferences(candidate.location, []byte(text.String()))
						if embedded == nil {
							embedded = parseEmbeddedSpec(ctx, []byte(text.String()), candidate.location)
						}
					}
				}
				if node.Data == "iframe" && strings.Contains(strings.ToLower(attrs["src"]), "swagger") {
					d.enqueue(candidate.location, attrs["src"], false)
				}
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
		visit(doc)
		if embedded != nil {
			return embedded, candidate.location, nil
		}
		// SPA documentation often omits its download link from the initial HTML.
		// Probe a small, explicit set of conventional spec locations before bundles.
		for _, ref := range []string{"openapi.json", "openapi.yaml", "openapi.yml", "swagger.json", "/openapi.json", "/openapi.yaml", "/v3/api-docs"} {
			d.enqueue(candidate.location, ref, false)
		}
		for i, src := range scripts {
			if i >= 4 {
				break
			}
			d.enqueue(candidate.location, src, true)
		}
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	return nil, nil, fmt.Errorf("no OpenAPI 3.x spec found in documentation (tried %d URLs); provide its spec URL directly; prose-only docs and JavaScript-generated schemas are not inferred", d.requests)
}

func (d *documentDiscovery) enqueue(base *url.URL, ref string, script bool) {
	if len(d.seen) >= 64 {
		return
	}
	relative, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || ref == "" {
		return
	}
	target := base.ResolveReference(relative)
	target.Fragment = ""
	target.RawFragment = ""
	if !strings.EqualFold(target.Scheme, d.origin.Scheme) || !strings.EqualFold(target.Host, d.origin.Host) || target.User != nil {
		return
	}
	if _, err := httpURL(target.String()); err != nil {
		return
	}
	key := target.String()
	if d.seen[key] {
		return
	}
	d.seen[key] = true
	d.queue = append(d.queue, discoveryCandidate{location: target, script: script})
}

func (d *documentDiscovery) fetch(location *url.URL) ([]byte, string, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, "", err
	}
	d.requests++
	req, err := http.NewRequestWithContext(d.ctx, "GET", location.String(), nil)
	if err != nil {
		return nil, "", err
	}
	if err := d.auth.prepare(req); err != nil {
		return nil, "", fmt.Errorf("spec authentication failed: %w", err)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch documentation/spec: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("fetch documentation/spec: HTTP %d", resp.StatusCode)
	}
	// Enforce both per-document and aggregate limits without unbounded draining.
	remaining := maxDiscoveryBytes - d.totalBytes
	if remaining <= 0 {
		return nil, "", fmt.Errorf("documentation discovery exceeds %d bytes", maxDiscoveryBytes)
	}
	limit := min(maxBytes, remaining)
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit+1)))
	d.totalBytes += len(data)
	if len(data) > limit {
		return nil, "", fmt.Errorf("documentation/spec exceeds discovery byte limit")
	}
	return data, resp.Header.Get("Content-Type"), err
}

func specReference(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	name := strings.ToLower(path.Base(u.Path))
	return strings.Contains(name, "openapi") || strings.Contains(name, "swagger") || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

var jsConfigURL = regexp.MustCompile(`(?i)(?:["']?(?:url|spec-url|specUrl|configUrl)["']?)\s*:\s*["']([^"'\s]+)["']`)
var jsSpecPath = regexp.MustCompile(`["']([^"'\s<>]*(?:openapi|swagger)[^"'\s<>]*\.(?:json|yaml|yml)(?:\?[^"'\s<>]*)?)["']`)
var jsSpecObject = regexp.MustCompile(`\bspec\s*:\s*(\{)`)

func (d *documentDiscovery) scriptReferences(base *url.URL, data []byte) {
	for _, pattern := range []*regexp.Regexp{jsConfigURL, jsSpecPath} {
		for _, match := range pattern.FindAllSubmatch(data, 32) {
			d.enqueue(base, string(match[1]), false)
		}
	}
	var config map[string]any
	if json.Unmarshal(data, &config) == nil {
		d.configReferences(base, config)
	}
}

func (d *documentDiscovery) configReferences(base *url.URL, config map[string]any) {
	for _, key := range []string{"url", "specUrl", "spec-url", "configUrl"} {
		if raw, ok := config[key].(string); ok {
			d.enqueue(base, raw, false)
		}
	}
	if urls, ok := config["urls"].([]any); ok {
		for _, item := range urls {
			if entry, ok := item.(map[string]any); ok {
				if raw, ok := entry["url"].(string); ok {
					d.enqueue(base, raw, false)
				}
			}
		}
	}
}

func parseEmbeddedSpec(ctx context.Context, data []byte, location *url.URL) *openapi3.T {
	candidates := [][]byte{data}
	for _, match := range jsSpecObject.FindAllSubmatchIndex(data, 8) {
		var raw json.RawMessage
		if json.NewDecoder(bytes.NewReader(data[match[2]:])).Decode(&raw) == nil {
			candidates = append(candidates, raw)
		}
	}
	for _, candidate := range candidates {
		var value map[string]json.RawMessage
		if json.Unmarshal(candidate, &value) != nil {
			continue
		}
		if nested := value["spec"]; nested != nil {
			candidate = nested
		}
		var header struct {
			OpenAPI string `json:"openapi"`
		}
		if json.Unmarshal(candidate, &header) != nil || !strings.HasPrefix(header.OpenAPI, "3.") {
			continue
		}
		loader := openapi3.NewLoader()
		loader.Context = ctx
		doc, err := loader.LoadFromDataWithPath(candidate, location)
		if err == nil && doc.Paths != nil {
			return doc
		}
	}
	return nil
}
