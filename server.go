package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxBytes = 8 << 20

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if len(b) > maxBytes {
		return nil, fmt.Errorf("document or response exceeds %d bytes", maxBytes)
	}
	return b, err
}

func httpURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("expected an absolute HTTP(S) URL without credentials or fragment")
	}
	return u, nil
}

func newServer(ctx context.Context, specURL, baseURL, token string, client *http.Client) (*mcp.Server, int, error) {
	location, err := httpURL(specURL)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", location.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch spec: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, 0, fmt.Errorf("fetch spec: HTTP %d", resp.StatusCode)
	}
	data, err := readLimited(resp.Body)
	if err != nil {
		return nil, 0, err
	}
	loader := openapi3.NewLoader()
	loader.Context = ctx
	doc, err := loader.LoadFromDataWithPath(data, location)
	if err != nil {
		return nil, 0, fmt.Errorf("parse OpenAPI: %w", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") || doc.Paths == nil {
		return nil, 0, fmt.Errorf("an OpenAPI 3.x document with paths is required")
	}
	if baseURL == "" {
		baseURL = "/"
		if len(doc.Servers) > 0 {
			baseURL = doc.Servers[0].URL
			for name, v := range doc.Servers[0].Variables {
				baseURL = strings.ReplaceAll(baseURL, "{"+name+"}", v.Default)
			}
		}
		relative, e := url.Parse(baseURL)
		if e != nil {
			return nil, 0, e
		}
		baseURL = location.ResolveReference(relative).String()
	}
	base, err := httpURL(baseURL)
	if err != nil {
		return nil, 0, err
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "api-mcp", Version: "0.1.0"}, nil)
	paths := make([]string, 0)
	for p := range doc.Paths.Map() {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	names := map[string]bool{}
	count := 0
	for _, path := range paths {
		item := doc.Paths.Value(path)
		methods := make([]string, 0)
		for method := range item.Operations() {
			methods = append(methods, method)
		}
		sort.Strings(methods)
		for _, method := range methods {
			op := item.GetOperation(method)
			route, err := makeRoute(doc, item, op, method, path, base, token, client)
			if err != nil {
				return nil, 0, fmt.Errorf("%s %s: %w", method, path, err)
			}
			name := op.OperationID
			if name == "" {
				name = strings.ToLower(method) + "_" + path
			}
			name = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`).ReplaceAllString(name, "_")
			if len(name) > 110 {
				name = name[:110]
			}
			original := name
			for n := 2; names[name]; n++ {
				name = fmt.Sprintf("%s_%d", original, n)
			}
			names[name] = true
			description := strings.TrimSpace(op.Summary + "\n" + op.Description)
			description = strings.TrimSpace(description + "\n" + method + " " + path)
			server.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: route.schema}, route.call)
			count++
		}
	}
	if count == 0 {
		return nil, 0, fmt.Errorf("spec contains no operations")
	}
	return server, count, nil
}

type route struct {
	method, path, token, media string
	base                       *url.URL
	client                     *http.Client
	params                     []*openapi3.Parameter
	schema                     map[string]any
	validator                  *jsonschema.Resolved
}

func object() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}
func property(s map[string]any, name string, value any, required bool) {
	s["properties"].(map[string]any)[name] = value
	if required {
		r, _ := s["required"].([]string)
		s["required"] = append(r, name)
	}
}

func makeRoute(doc *openapi3.T, item *openapi3.PathItem, op *openapi3.Operation, method, path string, base *url.URL, token string, client *http.Client) (*route, error) {
	r := &route{method: method, path: path, base: base, token: token, client: client, schema: object()}
	// Operation parameters override path-level parameters.
	merged := map[string]*openapi3.Parameter{}
	for _, list := range []openapi3.Parameters{item.Parameters, op.Parameters} {
		for _, ref := range list {
			if ref.Value == nil {
				return nil, fmt.Errorf("unresolved parameter")
			}
			p := ref.Value
			merged[p.In+":"+p.Name] = p
		}
	}
	keys := make([]string, 0)
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	groups := map[string]map[string]any{}
	for _, k := range keys {
		p := merged[k]
		if p.Schema == nil {
			return nil, fmt.Errorf("content-based parameters are unsupported")
		}
		if p.In != "path" && p.In != "query" && p.In != "header" && p.In != "cookie" {
			return nil, fmt.Errorf("unsupported parameter location %q", p.In)
		}
		if p.Style != "" && p.Style != "form" && p.Style != "simple" && p.Style != "deepObject" && p.Style != "spaceDelimited" && p.Style != "pipeDelimited" {
			return nil, fmt.Errorf("unsupported parameter style %q", p.Style)
		}
		b, err := json.Marshal(p.Schema)
		if err != nil {
			return nil, err
		}
		var schema map[string]any
		if err = json.Unmarshal(b, &schema); err != nil {
			return nil, err
		}
		if p.Description != "" {
			schema["description"] = p.Description
		}
		g := groups[p.In]
		if g == nil {
			g = object()
			groups[p.In] = g
		}
		property(g, p.Name, schema, p.Required || p.In == "path")
		r.params = append(r.params, p)
	}
	for _, name := range []string{"path", "query", "header", "cookie"} {
		if g := groups[name]; g != nil {
			_, required := g["required"]
			property(r.schema, name, g, required)
		}
	}
	if op.RequestBody != nil {
		body := op.RequestBody.Value
		if body == nil {
			return nil, fmt.Errorf("unresolved request body")
		}
		for _, media := range []string{"application/json", "application/x-www-form-urlencoded", "multipart/form-data", "text/plain"} {
			if body.Content[media] != nil {
				r.media = media
				break
			}
		}
		if r.media == "" {
			for _, media := range sortedMedia(body.Content) {
				if strings.HasSuffix(media, "+json") {
					r.media = media
					break
				}
			}
		}
		if r.media == "" {
			media := sortedMedia(body.Content)
			if len(media) == 0 {
				return nil, fmt.Errorf("request body has no media types")
			}
			r.media = media[0]
		}
		schema := any(map[string]any{})
		if ref := body.Content[r.media].Schema; ref != nil {
			b, e := json.Marshal(ref)
			if e != nil {
				return nil, e
			}
			if e = json.Unmarshal(b, &schema); e != nil {
				return nil, e
			}
		}
		property(r.schema, "body", schema, body.Required)
	}
	// Retain local schema references, including recursive models.
	if doc.Components != nil && len(doc.Components.Schemas) > 0 {
		r.schema["$defs"] = doc.Components.Schemas
	}
	b, err := json.Marshal(r.schema)
	if err != nil {
		return nil, err
	}
	b = bytes.ReplaceAll(b, []byte("#/components/schemas/"), []byte("#/$defs/"))
	var raw any
	if err = json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	normalizeSchema(raw)
	b, err = json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &r.schema); err != nil {
		return nil, err
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(b, &schema); err != nil {
		return nil, err
	}
	r.validator, err = schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("tool schema: %w", err)
	}
	return r, nil
}

func sortedMedia(c openapi3.Content) []string {
	var keys []string
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func normalizeSchema(v any) {
	switch x := v.(type) {
	case map[string]any:
		if nullable, _ := x["nullable"].(bool); nullable {
			if typ, ok := x["type"].(string); ok {
				x["type"] = []any{typ, "null"}
			}
		}
		delete(x, "nullable")
		for _, pair := range [][2]string{{"exclusiveMinimum", "minimum"}, {"exclusiveMaximum", "maximum"}} {
			if exclusive, ok := x[pair[0]].(bool); ok {
				delete(x, pair[0])
				if exclusive {
					if bound, exists := x[pair[1]]; exists {
						x[pair[0]] = bound
						delete(x, pair[1])
					}
				}
			}
		}
		for _, v := range x {
			normalizeSchema(v)
		}
	case []any:
		for _, v := range x {
			normalizeSchema(v)
		}
	}
}

func failure(err error) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
}
func (r *route) call(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args map[string]any
	if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
		return failure(fmt.Errorf("invalid arguments: %w", err))
	}
	if err := r.validator.Validate(args); err != nil {
		return failure(fmt.Errorf("invalid arguments: %w", err))
	}
	target := *r.base
	path := r.path
	query := target.Query()
	headers := http.Header{}
	cookies := []*http.Cookie{}
	for _, p := range r.params {
		group, _ := args[p.In].(map[string]any)
		value, exists := group[p.Name]
		if !exists {
			continue
		}
		serialized, err := serialize(p, value)
		if err != nil {
			return failure(err)
		}
		switch p.In {
		case "path":
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(serialized.Get(p.Name)))
		case "query":
			for key, values := range serialized {
				for _, v := range values {
					query.Add(key, v)
				}
			}
		case "header":
			headers.Set(p.Name, serialized.Get(p.Name))
		case "cookie":
			for key, values := range serialized {
				for _, v := range values {
					cookies = append(cookies, &http.Cookie{Name: key, Value: v})
				}
			}
		}
	}
	escaped := strings.TrimRight(target.EscapedPath(), "/") + path
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return failure(err)
	}
	target.Path = decoded
	target.RawPath = escaped
	target.RawQuery = query.Encode()
	var body io.Reader
	contentType := r.media
	if value, ok := args["body"]; ok {
		switch r.media {
		case "multipart/form-data":
			obj, ok := value.(map[string]any)
			if !ok {
				return failure(fmt.Errorf("multipart body must be an object"))
			}
			var buffer bytes.Buffer
			writer := multipart.NewWriter(&buffer)
			for name, value := range obj {
				// Binary properties use base64 strings; never read local agent files.
				schema := r.schema["properties"].(map[string]any)["body"]
				binary := binaryProperty(r.schema, schema, name)
				values, ok := value.([]any)
				if !ok {
					values = []any{value}
				}
				for _, v := range values {
					if binary {
						data, e := base64.StdEncoding.DecodeString(scalar(v))
						if e != nil {
							return failure(fmt.Errorf("multipart field %s requires base64", name))
						}
						part, e := writer.CreateFormFile(name, name+".bin")
						if e != nil {
							return failure(e)
						}
						if _, e = part.Write(data); e != nil {
							return failure(e)
						}
					} else if e := writer.WriteField(name, scalar(v)); e != nil {
						return failure(e)
					}
				}
			}
			if e := writer.Close(); e != nil {
				return failure(e)
			}
			contentType = writer.FormDataContentType()
			body = &buffer
		case "text/plain":
			s, ok := value.(string)
			if !ok {
				return failure(fmt.Errorf("text body must be a string"))
			}
			body = strings.NewReader(s)
		case "application/x-www-form-urlencoded":
			obj, ok := value.(map[string]any)
			if !ok {
				return failure(fmt.Errorf("form body must be an object"))
			}
			form := url.Values{}
			for k, v := range obj {
				if arr, ok := v.([]any); ok {
					for _, v := range arr {
						form.Add(k, scalar(v))
					}
				} else {
					form.Set(k, scalar(v))
				}
			}
			body = strings.NewReader(form.Encode())
		default:
			if r.media != "application/json" && !strings.HasSuffix(r.media, "+json") {
				text, ok := value.(string)
				if !ok {
					return failure(fmt.Errorf("%s body must be a string", r.media))
				}
				body = strings.NewReader(text)
				break
			}
			b, e := json.Marshal(value)
			if e != nil {
				return failure(e)
			}
			body = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target.String(), body)
	if err != nil {
		return failure(err)
	}
	req.Header = headers
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return failure(fmt.Errorf("upstream request failed"))
	}
	defer resp.Body.Close()
	b, err := readLimited(resp.Body)
	if err != nil {
		return failure(err)
	}
	result := map[string]any{"status": resp.StatusCode, "contentType": resp.Header.Get("Content-Type"), "body": string(b)}
	var value any
	if json.Unmarshal(b, &value) == nil {
		result["body"] = value
	}
	encoded, _ := json.Marshal(result)
	return &mcp.CallToolResult{IsError: resp.StatusCode >= 300, Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}}}, nil
}

func scalar(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
func serialize(p *openapi3.Parameter, v any) (url.Values, error) {
	out := url.Values{}
	style := p.Style
	if style == "" {
		if p.In == "query" || p.In == "cookie" {
			style = "form"
		} else {
			style = "simple"
		}
	}
	explode := style == "form"
	if p.Explode != nil {
		explode = *p.Explode
	}
	switch value := v.(type) {
	case []any:
		parts := make([]string, len(value))
		for i, v := range value {
			parts[i] = scalar(v)
		}
		if style == "form" && explode {
			out[p.Name] = parts
		} else {
			sep := ","
			if style == "spaceDelimited" {
				sep = " "
			}
			if style == "pipeDelimited" {
				sep = "|"
			}
			out.Set(p.Name, strings.Join(parts, sep))
		}
	case map[string]any:
		keys := make([]string, 0)
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := []string{}
		for _, key := range keys {
			s := scalar(value[key])
			if style == "deepObject" {
				out.Set(p.Name+"["+key+"]", s)
			} else if style == "form" && explode {
				out.Set(key, s)
			} else if explode {
				parts = append(parts, key+"="+s)
			} else {
				parts = append(parts, key, s)
			}
		}
		if len(parts) > 0 {
			out.Set(p.Name, strings.Join(parts, ","))
		}
	default:
		out.Set(p.Name, scalar(v))
	}
	if p.In == "path" || p.In == "header" {
		if len(out[p.Name]) > 1 {
			out.Set(p.Name, strings.Join(out[p.Name], ","))
		}
	}
	return out, nil
}

// Resolve a multipart property schema to recognize OpenAPI binary fields.
func binaryProperty(root map[string]any, schema any, name string) bool {
	resolve := func(value any) map[string]any {
		node, _ := value.(map[string]any)
		for depth := 0; depth < 32 && node != nil; depth++ {
			ref, _ := node["$ref"].(string)
			if !strings.HasPrefix(ref, "#/$defs/") {
				return node
			}
			defs, _ := root["$defs"].(map[string]any)
			key := strings.TrimPrefix(ref, "#/$defs/")
			key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
			node, _ = defs[key].(map[string]any)
		}
		return node
	}
	node := resolve(schema)
	props, _ := node["properties"].(map[string]any)
	field := resolve(props[name])
	if field["type"] == "array" {
		field = resolve(field["items"])
	}
	return field["format"] == "binary"
}
