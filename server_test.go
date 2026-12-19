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

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testSpec = `openapi: 3.0.3
info: {title: Test API, version: '1'}
servers: [{url: /api}]
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get:
      operationId: getPet
      summary: Fetch a pet
      parameters:
        - {name: tags, in: query, schema: {type: array, items: {type: string}}}
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
      responses: {'200': {description: OK}}
    post:
      operationId: createPet
      requestBody:
        required: true
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Pet'}
      responses: {'201': {description: Created}}
  /failure:
    get:
      responses: {'500': {description: Failure}}
components:
  schemas:
    Pet:
      type: object
      required: [name]
      properties:
        name: {type: string, minLength: 1}
        age: {type: integer, minimum: 0}
        child: {$ref: '#/components/schemas/Pet'}
`

func connectTest(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestDiscoveryAndForwarding(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing auth")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/openapi.yaml" {
			fmt.Fprint(w, testSpec)
			return
		}
		calls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /api/pets/a/b":
			if !strings.Contains(r.RequestURI, "a%2Fb") {
				t.Errorf("path not escaped: %s", r.RequestURI)
			}
			if got := r.URL.Query()["tags"]; len(got) != 2 || got[0] != "red" || got[1] != "blue" {
				t.Errorf("query: %v", got)
			}
			if r.Header.Get("X-Trace") != "trace" {
				t.Error("missing header")
			}
			cookie, err := r.Cookie("session")
			if err != nil || cookie.Value != "cookie" {
				t.Error("missing cookie")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"name":"Kitty"}`)
		case "POST /api/pets/1":
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("missing content type")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["name"] != "Kitty" {
				t.Errorf("body: %v %v", body, err)
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"created":true}`)
		case "GET /api/failure":
			w.WriteHeader(500)
			fmt.Fprint(w, "upstream failure")
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	server, count, err := newServer(context.Background(), upstream.URL+"/openapi.yaml", "", "secret", upstream.Client())
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("count=%d", count)
	}
	cs := connectTest(t, server)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 3 {
		t.Fatalf("tools=%v", tools)
	}
	for _, tt := range []struct {
		name string
		args map[string]any
		fail bool
	}{
		{"getPet", map[string]any{"path": map[string]any{"id": "a/b"}, "query": map[string]any{"tags": []string{"red", "blue"}}, "header": map[string]any{"X-Trace": "trace"}, "cookie": map[string]any{"session": "cookie"}}, false},
		{"createPet", map[string]any{"path": map[string]any{"id": "1"}, "body": map[string]any{"name": "Kitty", "child": map[string]any{"name": "Baby"}}}, false},
		{"get__failure", map[string]any{}, true},
		{"createPet", map[string]any{"path": map[string]any{"id": "1"}, "body": map[string]any{"age": -1}}, true},
		{"getPet", map[string]any{}, true},
		{"getPet", map[string]any{"path": map[string]any{"id": 123}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.name, Arguments: tt.args})
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError != tt.fail {
				t.Fatalf("result=%+v content=%+v", result, result.Content)
			}
		})
	}
	if calls.Load() != 3 {
		t.Fatalf("invalid calls reached upstream: %d", calls.Load())
	}
}

func TestBaseOverrideAndRedirect(t *testing.T) {
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/spec" {
			fmt.Fprint(w, testSpec)
			return
		}
		if r.URL.Path != "/override/failure" {
			t.Errorf("base override not used: %s", r.URL.Path)
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer upstream.Close()
	client := upstream.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	server, _, err := newServer(context.Background(), upstream.URL+"/spec", upstream.URL+"/override", "secret", client)
	if err != nil {
		t.Fatal(err)
	}
	cs := connectTest(t, server)
	_, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get__failure", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if leaked.Load() {
		t.Fatal("followed redirect")
	}
}

func TestMultipartUpload(t *testing.T) {
	spec := `{"openapi":"3.0.3","info":{"title":"Upload","version":"1"},"paths":{"/upload":{"post":{"operationId":"upload","requestBody":{"required":true,"content":{"multipart/form-data":{"schema":{"type":"object","required":["file","title"],"properties":{"file":{"type":"string","format":"binary"},"title":{"type":"string"}}}}}},"responses":{"200":{"description":"OK"}}}}}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/spec" {
			fmt.Fprint(w, spec)
			return
		}
		if err := r.ParseMultipartForm(1024); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if r.FormValue("title") != "hello" {
			t.Error("missing title")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data := make([]byte, 5)
		if _, err = file.Read(data); err != nil {
			t.Error(err)
		}
		if string(data) != "hello" || header.Filename != "file.bin" {
			t.Errorf("file: %s %s", data, header.Filename)
		}
		fmt.Fprint(w, "uploaded")
	}))
	defer upstream.Close()
	server, _, err := newServer(context.Background(), upstream.URL+"/spec", "", "", upstream.Client())
	if err != nil {
		t.Fatal(err)
	}
	cs := connectTest(t, server)
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "upload", Arguments: map[string]any{"body": map[string]any{"file": "aGVsbG8=", "title": "hello"}}})
	if err != nil || result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestSerializations(t *testing.T) {
	for _, tt := range []struct {
		style    string
		value    any
		expected string
	}{
		{"form", []any{"a", "b"}, "x=a&x=b"},
		{"deepObject", map[string]any{"a": "b"}, "x%5Ba%5D=b"},
		{"spaceDelimited", []any{"a", "b"}, "x=a+b"},
		{"pipeDelimited", []any{"a", "b"}, "x=a%7Cb"},
	} {
		t.Run(tt.style, func(t *testing.T) {
			values, err := serialize(&openapi3.Parameter{Name: "x", In: "query", Style: tt.style}, tt.value)
			if err != nil || values.Encode() != tt.expected {
				t.Fatalf("got %s, %v", values.Encode(), err)
			}
		})
	}
}
