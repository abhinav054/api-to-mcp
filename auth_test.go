package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAuthenticationMethods(t *testing.T) {
	t.Setenv("TEST_API_SECRET", "environment-secret")
	for _, tt := range []struct {
		name   string
		config AuthConfig
		check  func(*testing.T, *http.Request)
	}{
		{"bearer", AuthConfig{Type: "bearer", TokenEnv: "TEST_API_SECRET"}, func(t *testing.T, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer environment-secret" {
				t.Error("bad bearer")
			}
		}},
		{"basic", AuthConfig{Type: "basic", Username: "user", PasswordEnv: "TEST_API_SECRET"}, func(t *testing.T, r *http.Request) {
			u, p, ok := r.BasicAuth()
			if !ok || u != "user" || p != "environment-secret" {
				t.Error("bad basic auth")
			}
		}},
		{"header key", AuthConfig{Type: "api_key", In: "header", Name: "X-API-Key", ValueEnv: "TEST_API_SECRET"}, func(t *testing.T, r *http.Request) {
			if r.Header.Get("X-API-Key") != "environment-secret" {
				t.Error("bad header key")
			}
		}},
		{"query key", AuthConfig{Type: "api_key", In: "query", Name: "key", Value: "a+b&c"}, func(t *testing.T, r *http.Request) {
			if r.URL.Query().Get("key") != "a+b&c" || len(r.URL.Query()["key"]) != 1 {
				t.Error("bad query key")
			}
		}},
		{"cookie", AuthConfig{Type: "api_key", In: "cookie", Name: "session", Value: "secret"}, func(t *testing.T, r *http.Request) {
			c, e := r.Cookie("session")
			if e != nil || c.Value != "secret" || len(r.Cookies()) != 2 {
				t.Error("bad cookie")
			}
		}},
		{"custom", AuthConfig{Type: "custom", HeaderEnv: map[string]string{"Authorization": "TEST_API_SECRET"}, Headers: map[string]string{"X-Tenant": "tenant"}}, func(t *testing.T, r *http.Request) {
			if r.Header.Get("Authorization") != "environment-secret" || r.Header.Get("X-Tenant") != "tenant" {
				t.Error("bad custom headers")
			}
		}},
		{"none", AuthConfig{Type: "none"}, func(t *testing.T, r *http.Request) {
			if r.Header.Get("Authorization") != "agent-value" {
				t.Error("none changed request")
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			auth, err := compileAuth(context.Background(), tt.config, &http.Client{})
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequest("GET", "http://example.test/?key=agent-value", nil)
			req.Header.Set("Authorization", "agent-value")
			req.Header.Set("X-API-Key", "agent-value")
			req.AddCookie(&http.Cookie{Name: "session", Value: "agent-value"})
			req.AddCookie(&http.Cookie{Name: "other", Value: "preserved"})
			if err = auth.prepare(req); err != nil {
				t.Fatal(err)
			}
			tt.check(t, req)
		})
	}
}

func TestInvalidAuthentication(t *testing.T) {
	t.Setenv("EMPTY_AUTH_SECRET", "")
	for _, config := range []AuthConfig{
		{Type: "unknown"}, {Type: "bearer"}, {Type: "bearer", Token: "secret", TokenEnv: "X"},
		{Type: "bearer", TokenEnv: "EMPTY_AUTH_SECRET"}, {Type: "bearer", Token: "secret\r\nInjected: true"},
		{Type: "basic", Username: "bad:name"}, {Type: "api_key", In: "body", Name: "key", Value: "secret"},
		{Type: "api_key", In: "header", Name: "Host", Value: "evil.test"}, {Type: "api_key", In: "cookie", Name: "bad;name", Value: "secret"},
		{Type: "custom"}, {Type: "custom", Headers: map[string]string{"X": "secret\n"}},
		{Type: "custom", Headers: map[string]string{"X-Key": "a", "x-key": "b"}},
		{Type: "oauth2"}, {Type: "oauth2", OAuth2: &OAuthConfig{TokenURL: "http://example.test/token", ClientID: "id", ClientSecret: "secret"}},
		{Type: "oauth2", OAuth2: &OAuthConfig{TokenURL: "https://example.test/token", ClientID: "id", ClientSecret: "secret", GrantType: "password"}},
	} {
		if _, err := compileAuth(context.Background(), config, &http.Client{}); err == nil {
			t.Errorf("accepted invalid auth type=%s", config.Type)
		}
	}
	a, _ := compileAuth(context.Background(), AuthConfig{Type: "bearer", Token: "a"}, &http.Client{})
	b, _ := compileAuth(context.Background(), AuthConfig{Type: "basic", Username: "b"}, &http.Client{})
	if _, err := combineAuth(a, b); err == nil {
		t.Fatal("allowed competing Authorization credentials")
	}
}

func TestOAuthClientCredentials(t *testing.T) {
	for _, style := range []string{"basic", "body"} {
		t.Run(style, func(t *testing.T) {
			var calls atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				r.ParseForm()
				if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != "read write" || r.Form.Get("audience") != "api" {
					t.Error("incorrect token request")
				}
				if style == "basic" {
					id, secret, ok := r.BasicAuth()
					if !ok || id != "client" || secret != "secret" {
						t.Error("missing basic client auth")
					}
				} else if r.Form.Get("client_id") != "client" || r.Form.Get("client_secret") != "secret" || r.Header.Get("Authorization") != "" {
					t.Error("incorrect body client auth")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"access_token":"oauth-secret","token_type":"Bearer","expires_in":3600}`)
			}))
			defer endpoint.Close()
			auth, err := compileAuth(context.Background(), AuthConfig{Type: "oauth2", OAuth2: &OAuthConfig{TokenURL: endpoint.URL, ClientID: "client", ClientSecret: "secret", Scopes: []string{"read", "write"}, Audience: "api", AuthStyle: style}}, endpoint.Client())
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r, _ := http.NewRequest("GET", "https://api.example.test", nil)
					if e := auth.prepare(r); e != nil {
						t.Error(e)
					}
					if r.Header.Get("Authorization") != "Bearer oauth-secret" {
						t.Error("missing OAuth token")
					}
				}()
			}
			wg.Wait()
			if calls.Load() != 1 {
				t.Fatalf("token not cached safely: %d requests", calls.Load())
			}
		})
	}
}

func TestOAuthRefreshRotationAndFailure(t *testing.T) {
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		count := calls.Add(1)
		expected := "refresh-1"
		if count > 1 {
			expected = "refresh-2"
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != expected {
			t.Error("incorrect refresh request")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"refresh-2","expires_in":1}`)
	}))
	defer endpoint.Close()
	auth, err := compileAuth(context.Background(), AuthConfig{Type: "oauth2", OAuth2: &OAuthConfig{GrantType: "refresh_token", TokenURL: endpoint.URL, ClientID: "client", RefreshToken: "refresh-1"}}, endpoint.Client())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		r, _ := http.NewRequest("GET", "https://example.test", nil)
		if err = auth.prepare(r); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("expired token not refreshed")
	}
	failureEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprint(w, "sensitive-provider-response")
	}))
	defer failureEndpoint.Close()
	auth, err = compileAuth(context.Background(), AuthConfig{Type: "oauth2", OAuth2: &OAuthConfig{TokenURL: failureEndpoint.URL, ClientID: "client", ClientSecret: "secret"}}, failureEndpoint.Client())
	if err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequest("GET", "https://example.test", nil)
	err = auth.prepare(r)
	if err == nil || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe token error: %v", err)
	}
}

func TestCredentialIsolationEndToEnd(t *testing.T) {
	var apiCalls atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			t.Error("API credentials leaked to spec host")
		}
		fmt.Fprint(w, discoverySpec)
	}))
	defer source.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		u, p, ok := r.BasicAuth()
		if !ok || u != "service" || p != "secret" {
			t.Error("missing API basic auth")
		}
		if r.Header.Get("X-API-Key") != "second-secret" {
			t.Error("missing combined key")
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer api.Close()
	cfg := Config{SpecURL: source.URL, BaseURL: api.URL, Auth: &AuthConfig{Type: "basic", Username: "service", Password: "secret"}, AdditionalAuth: []AuthConfig{{Type: "api_key", In: "header", Name: "X-API-Key", Value: "second-secret"}}}
	server, _, err := newConfiguredServer(context.Background(), cfg, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client := connectTest(t, server)
	tools, err := client.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(tools)
	if strings.Contains(string(metadata), "secret") {
		t.Fatal("secret in tool metadata")
	}
	result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if apiCalls.Load() != 1 {
		t.Fatal("missing API call")
	}
}

func TestSpecAuthentication(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Docs-Key") != "docs-secret" {
			t.Error("spec auth missing")
		}
		fmt.Fprint(w, discoverySpec)
	}))
	defer source.Close()
	cfg := Config{SpecURL: source.URL, SpecAuth: &AuthConfig{Type: "api_key", In: "header", Name: "X-Docs-Key", Value: "docs-secret"}}
	if _, _, err := newConfiguredServer(context.Background(), cfg, 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestSecuritySchemeSelection(t *testing.T) {
	data := `{"openapi":"3.0.3","info":{"title":"Security","version":"1"},"security":[{"basic":[],"key":[]}],"paths":{},"components":{"securitySchemes":{"basic":{"type":"http","scheme":"basic"},"key":{"type":"apiKey","in":"header","name":"X-Key"},"bearer":{"type":"http","scheme":"bearer"}}}}`
	doc, err := openapi3.NewLoader().LoadFromData([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	configs := map[string]AuthConfig{"basic": {Type: "basic", Username: "service", Password: "secret"}, "key": {Type: "api_key", In: "header", Name: "X-Key", Value: "key-secret"}}
	named := map[string]requestAuth{}
	for name, cfg := range configs {
		named[name], err = compileAuth(context.Background(), cfg, &http.Client{})
		if err != nil {
			t.Fatal(err)
		}
	}
	auth, err := operationAuth(doc, &openapi3.Operation{}, named, configs)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequest("GET", "http://example.test", nil)
	auth.prepare(r)
	if _, _, ok := r.BasicAuth(); !ok || r.Header.Get("X-Key") != "key-secret" {
		t.Fatal("AND requirement not combined")
	}
	empty := openapi3.SecurityRequirements{}
	auth, err = operationAuth(doc, &openapi3.Operation{Security: &empty}, named, configs)
	if err != nil {
		t.Fatal(err)
	}
	r, _ = http.NewRequest("GET", "http://example.test", nil)
	auth.prepare(r)
	if len(r.Header) != 0 {
		t.Fatal("public operation received credentials")
	}
	if _, err = operationAuth(doc, &openapi3.Operation{}, map[string]requestAuth{"basic": named["basic"]}, configs); err == nil {
		t.Fatal("missing AND credential accepted")
	}
	alternatives := openapi3.SecurityRequirements{openapi3.SecurityRequirement{"bearer": {}}, openapi3.SecurityRequirement{"basic": {}}}
	if _, err = operationAuth(doc, &openapi3.Operation{Security: &alternatives}, named, configs); err != nil {
		t.Fatal("OR alternative not selected:", err)
	}
	if err = matchScheme(doc.Components.SecuritySchemes["basic"].Value, AuthConfig{Type: "bearer"}); err == nil {
		t.Fatal("mismatched credentials accepted")
	}
}

func TestMutualTLS(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			t.Error("missing client cert")
		}
		fmt.Fprint(w, "ok")
	}))
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	cert := server.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "client.pem")
	keyPath := filepath.Join(dir, "client-key.pem")
	if err = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := configuredClient(5*time.Second, TLSConfig{CertFile: certPath, KeyFile: keyPath, CAFile: certPath})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	if _, err = configuredClient(time.Second, TLSConfig{CertFile: certPath}); err == nil {
		t.Fatal("missing key accepted")
	}
	untrusted, err := configuredClient(time.Second, TLSConfig{CertFile: certPath, KeyFile: keyPath})
	if err != nil {
		t.Fatal(err)
	}
	if resp, err = untrusted.Get(server.URL); err == nil {
		resp.Body.Close()
		t.Fatal("untrusted server certificate accepted")
	}
}

func TestConfigurationValidation(t *testing.T) {
	for _, data := range []string{`{"auth":{"type":"basic","passwrod":"secret"}}`, `{"auth_token":"secret"} {}`, `{"auth_token":`} {
		file := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(file, []byte(data), 0600)
		if _, err := readConfig(file); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
	if _, _, err := newConfiguredServer(context.Background(), Config{AuthToken: "legacy", Auth: &AuthConfig{Type: "none"}}, time.Second); err == nil {
		t.Fatal("conflicting config accepted")
	}
}

func TestRefreshTokenPersistence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "refresh-token")
	if err := os.WriteFile(file, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		count := calls.Add(1)
		expected := "initial"
		if count > 1 {
			expected = "rotated"
		}
		if r.Form.Get("refresh_token") != expected {
			t.Error("refresh token rotation lost across restart")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"token","refresh_token":"rotated","expires_in":3600}`)
	}))
	defer endpoint.Close()
	cfg := AuthConfig{Type: "oauth2", OAuth2: &OAuthConfig{GrantType: "refresh_token", TokenURL: endpoint.URL, ClientID: "client", RefreshTokenFile: file}}
	for i := 0; i < 2; i++ {
		auth, err := compileAuth(context.Background(), cfg, endpoint.Client())
		if err != nil {
			t.Fatal(err)
		}
		r, _ := http.NewRequest("GET", "https://example.test", nil)
		if err = auth.prepare(r); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(file)
	if err != nil || strings.TrimSpace(string(data)) != "rotated" {
		t.Fatalf("rotated token missing: %v", err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unsafe token permissions: %v", err)
	}
}
