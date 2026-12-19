package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const discoverySpec = `{"openapi":"3.0.3","info":{"title":"Docs API","version":"1"},"servers":[{"url":"./api"}],"paths":{"/ping":{"get":{"operationId":"ping","summary":"Ping API","responses":{"200":{"description":"OK"}}}}}}`

func TestDocumentationDiscovery(t *testing.T) {
	for _, tt := range []struct {
		name, page string
		resources  map[string]string
		specPath   string
	}{
		{"linked", `<html><a href="/contract/openapi.json">Download API</a></html>`, map[string]string{"/contract/openapi.json": discoverySpec}, "/contract/openapi.json"},
		{"redoc", `<redoc spec-url="/contract/spec"></redoc>`, map[string]string{"/contract/spec": discoverySpec}, "/contract/spec"},
		{"inline swagger URL", `<script>SwaggerUIBundle({url: '/contract/spec'})</script>`, map[string]string{"/contract/spec": discoverySpec}, "/contract/spec"},
		{"external swagger config", `<script src="/assets/swagger-init.js"></script>`, map[string]string{"/assets/swagger-init.js": `SwaggerUIBundle({configUrl:'/swagger-config'})`, "/swagger-config": `{"urls":[{"name":"API","url":"/contract/spec"}]}`, "/contract/spec": discoverySpec}, "/contract/spec"},
		{"SPA fallback", `<!doctype html><div id="root"></div><script type="module" src="/assets/main.js"></script>`, map[string]string{"/openapi.json": discoverySpec}, "/openapi.json"},
		{"bundle link", `<div id="root"></div><script src="/assets/main.js"></script>`, map[string]string{"/assets/main.js": `createElement("a",{href:"./contracts/openapi.json"},"Download")`, "/docs/contracts/openapi.json": discoverySpec}, "/docs/contracts/openapi.json"},
		{"embedded JSON", `<script type="application/json">` + discoverySpec + `</script>`, nil, "/docs/index.html"},
		{"embedded Swagger spec", `<script>SwaggerUIBundle({spec:` + discoverySpec + `})</script>`, nil, "/docs/index.html"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer secret" {
					t.Error("missing auth")
				}
				if r.URL.Path == "/docs/index.html" {
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, tt.page)
					return
				}
				if data, ok := tt.resources[r.URL.Path]; ok {
					fmt.Fprint(w, data)
					return
				}
				http.NotFound(w, r)
			}))
			defer upstream.Close()
			doc, location, err := loadDocument(context.Background(), upstream.URL+"/docs/index.html#/api", "secret", upstream.Client())
			if err != nil {
				t.Fatal(err)
			}
			if doc.Paths.Value("/ping") == nil {
				t.Fatal("missing path")
			}
			if location.Path != tt.specPath {
				t.Fatalf("spec location=%s want %s", location.Path, tt.specPath)
			}
		})
	}
}

func TestDocumentationEndToEnd(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<div id="root"></div>`)
		case "/openapi.json":
			fmt.Fprint(w, discoverySpec)
		case "/api/ping":
			fmt.Fprint(w, `{"pong":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	server, count, err := newServer(context.Background(), upstream.URL+"/#/api", "", "", upstream.Client())
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatal(count)
	}
	client := connectTest(t, server)
	tools, err := client.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "ping" {
		t.Fatalf("tools=%+v err=%v", tools, err)
	}
	result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	var payload struct {
		Body map[string]bool `json:"body"`
	}
	if err = json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &payload); err != nil || !payload.Body["pong"] {
		t.Fatalf("payload=%+v err=%v", payload, err)
	}
}

func TestDiscoveryOriginAndRedirectPolicy(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1); fmt.Fprint(w, discoverySpec) }))
	defer other.Close()
	var requests atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<a href="%s/openapi.json">External spec</a><redoc spec-url="/redirect"></redoc>`, other.URL)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, other.URL+"/openapi.json", 302)
			return
		}
		http.NotFound(w, r)
	}))
	defer source.Close()
	_, _, err := loadDocument(context.Background(), source.URL, "secret", source.Client())
	if err == nil || !strings.Contains(err.Error(), "no OpenAPI") {
		t.Fatalf("expected discovery failure, got %v", err)
	}
	if leaked.Load() != 0 {
		t.Fatal("cross-origin request or redirect leaked credentials")
	}
	if requests.Load() > maxDiscoveryRequests {
		t.Fatalf("too many requests: %d", requests.Load())
	}
}

func TestDiscoveryFailures(t *testing.T) {
	t.Run("request budget", func(t *testing.T) {
		var calls atomic.Int32
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<a href="/p%d/openapi.json">Next</a>`, calls.Load())
		}))
		defer source.Close()
		_, _, err := loadDocument(context.Background(), source.URL, "", source.Client())
		if err == nil {
			t.Fatal("expected error")
		}
		if calls.Load() != maxDiscoveryRequests {
			t.Fatalf("calls=%d", calls.Load())
		}
	})
	t.Run("malformed spec", func(t *testing.T) {
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"openapi":"3.0.3","paths":{"/x":{"get":{"parameters":[{"$ref":"#/missing"}]}}}}`)
		}))
		defer source.Close()
		_, _, err := loadDocument(context.Background(), source.URL, "", source.Client())
		if err == nil || !strings.Contains(err.Error(), "parse OpenAPI") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
		defer cancel()
		time.Sleep(time.Millisecond)
		_, _, err := loadDocument(ctx, "http://127.0.0.1/", "", &http.Client{})
		if err == nil {
			t.Fatal("expected cancellation")
		}
	})
}
