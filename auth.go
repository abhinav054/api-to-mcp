package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// Secret values may be supplied literally or by environment variable, never both.
// They are compiled once at startup and never included in tool metadata.
type AuthConfig struct {
	Type        string            `json:"type"`
	Token       string            `json:"token,omitempty"`
	TokenEnv    string            `json:"token_env,omitempty"`
	Username    string            `json:"username,omitempty"`
	UsernameEnv string            `json:"username_env,omitempty"`
	Password    string            `json:"password,omitempty"`
	PasswordEnv string            `json:"password_env,omitempty"`
	In          string            `json:"in,omitempty"`
	Name        string            `json:"name,omitempty"`
	Value       string            `json:"value,omitempty"`
	ValueEnv    string            `json:"value_env,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	HeaderEnv   map[string]string `json:"header_env,omitempty"`
	OAuth2      *OAuthConfig      `json:"oauth2,omitempty"`
}

type OAuthConfig struct {
	GrantType        string   `json:"grant_type,omitempty"`
	TokenURL         string   `json:"token_url"`
	ClientID         string   `json:"client_id,omitempty"`
	ClientIDEnv      string   `json:"client_id_env,omitempty"`
	ClientSecret     string   `json:"client_secret,omitempty"`
	ClientSecretEnv  string   `json:"client_secret_env,omitempty"`
	RefreshToken     string   `json:"refresh_token,omitempty"`
	RefreshTokenEnv  string   `json:"refresh_token_env,omitempty"`
	RefreshTokenFile string   `json:"refresh_token_file,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	Audience         string   `json:"audience,omitempty"`
	AuthStyle        string   `json:"auth_style,omitempty"`
}

type TLSConfig struct {
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
	CAFile   string `json:"ca_file,omitempty"`
}

type Config struct {
	SpecURL        string       `json:"spec_url"`
	BaseURL        string       `json:"base_url,omitempty"`
	AuthToken      string       `json:"auth_token,omitempty"`
	Auth           *AuthConfig  `json:"auth,omitempty"`
	AdditionalAuth []AuthConfig `json:"additional_auth,omitempty"`
	// Keys are the exact names in components.securitySchemes.
	SecurityAuth map[string]AuthConfig `json:"security_auth,omitempty"`
	SpecAuth     *AuthConfig           `json:"spec_auth,omitempty"`
	TLS          TLSConfig             `json:"tls,omitempty"`
	SpecTLS      TLSConfig             `json:"spec_tls,omitempty"`
}

type requestAuth struct {
	apply func(*http.Request) error
	slots []string
}

func (a requestAuth) prepare(req *http.Request) error {
	if a.apply == nil {
		return nil
	}
	return a.apply(req)
}

func secret(literal, env, field string, required bool) (string, error) {
	if literal != "" && env != "" {
		return "", fmt.Errorf("%s and %s_env are mutually exclusive", field, field)
	}
	value := literal
	if env != "" {
		var ok bool
		value, ok = os.LookupEnv(env)
		if !ok || value == "" {
			return "", fmt.Errorf("environment variable for %s is unset or empty", field)
		}
	}
	if required && value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("%s must not contain line breaks", field)
	}
	return value, nil
}

func compileAuth(ctx context.Context, c AuthConfig, client *http.Client) (requestAuth, error) {
	switch strings.ToLower(c.Type) {
	case "none":
		return requestAuth{}, nil
	case "bearer":
		token, err := secret(c.Token, c.TokenEnv, "token", true)
		if err != nil {
			return requestAuth{}, err
		}
		return requestAuth{slots: []string{"header:authorization"}, apply: func(r *http.Request) error { r.Header.Set("Authorization", "Bearer "+token); return nil }}, nil
	case "basic":
		user, err := secret(c.Username, c.UsernameEnv, "username", true)
		if err != nil {
			return requestAuth{}, err
		}
		password, err := secret(c.Password, c.PasswordEnv, "password", false)
		if err != nil {
			return requestAuth{}, err
		}
		if strings.Contains(user, ":") {
			return requestAuth{}, fmt.Errorf("basic auth username must not contain a colon")
		}
		return requestAuth{slots: []string{"header:authorization"}, apply: func(r *http.Request) error { r.SetBasicAuth(user, password); return nil }}, nil
	case "api_key":
		value, err := secret(c.Value, c.ValueEnv, "value", true)
		if err != nil {
			return requestAuth{}, err
		}
		if c.Name == "" || strings.ContainsAny(c.Name, "\r\n") {
			return requestAuth{}, fmt.Errorf("API key name is required and must be valid")
		}
		switch c.In {
		case "header":
			if err := validateHeader(c.Name, value); err != nil {
				return requestAuth{}, err
			}
			return requestAuth{slots: []string{"header:" + strings.ToLower(c.Name)}, apply: func(r *http.Request) error { r.Header.Set(c.Name, value); return nil }}, nil
		case "query":
			return requestAuth{slots: []string{"query:" + c.Name}, apply: func(r *http.Request) error {
				q := r.URL.Query()
				q.Set(c.Name, value)
				r.URL.RawQuery = q.Encode()
				return nil
			}}, nil
		case "cookie":
			cookie := &http.Cookie{Name: c.Name, Value: value}
			if cookie.Valid() != nil {
				return requestAuth{}, fmt.Errorf("invalid authentication cookie")
			}
			return requestAuth{slots: []string{"cookie:" + c.Name}, apply: func(r *http.Request) error {
				existing := r.Cookies()
				r.Header.Del("Cookie")
				for _, old := range existing {
					if old.Name != c.Name {
						r.AddCookie(old)
					}
				}
				r.AddCookie(cookie)
				return nil
			}}, nil
		default:
			return requestAuth{}, fmt.Errorf("api_key in must be header, query, or cookie")
		}
	case "custom":
		headers := map[string]string{}
		for name, value := range c.Headers {
			headers[name] = value
		}
		for name, env := range c.HeaderEnv {
			canonical := http.CanonicalHeaderKey(name)
			for existing := range headers {
				if http.CanonicalHeaderKey(existing) == canonical {
					return requestAuth{}, fmt.Errorf("duplicate custom authentication header")
				}
			}
			value, err := secret("", env, "custom header", true)
			if err != nil {
				return requestAuth{}, err
			}
			headers[name] = value
		}
		if len(headers) == 0 {
			return requestAuth{}, fmt.Errorf("custom auth requires headers or header_env")
		}
		slots := []string{}
		seen := map[string]bool{}
		for name, value := range headers {
			if err := validateHeader(name, value); err != nil {
				return requestAuth{}, err
			}
			key := strings.ToLower(name)
			if seen[key] {
				return requestAuth{}, fmt.Errorf("duplicate custom authentication header")
			}
			seen[key] = true
			slots = append(slots, "header:"+key)
		}
		return requestAuth{slots: slots, apply: func(r *http.Request) error {
			for name, value := range headers {
				r.Header.Set(name, value)
			}
			return nil
		}}, nil
	case "mtls":
		transport, ok := client.Transport.(*http.Transport)
		if !ok || transport.TLSClientConfig == nil || len(transport.TLSClientConfig.Certificates) == 0 {
			return requestAuth{}, fmt.Errorf("mtls requires TLS cert_file and key_file")
		}
		return requestAuth{}, nil
	case "oauth2":
		if c.OAuth2 == nil {
			return requestAuth{}, fmt.Errorf("oauth2 configuration is required")
		}
		o := c.OAuth2
		endpoint, err := httpURL(o.TokenURL)
		if err != nil {
			return requestAuth{}, fmt.Errorf("invalid OAuth token_url")
		}
		if endpoint.Scheme != "https" && endpoint.Hostname() != "localhost" && endpoint.Hostname() != "127.0.0.1" && endpoint.Hostname() != "::1" {
			return requestAuth{}, fmt.Errorf("OAuth token_url must use HTTPS (except localhost)")
		}
		id, err := secret(o.ClientID, o.ClientIDEnv, "client_id", true)
		if err != nil {
			return requestAuth{}, err
		}
		password, err := secret(o.ClientSecret, o.ClientSecretEnv, "client_secret", false)
		if err != nil {
			return requestAuth{}, err
		}
		style := oauth2.AuthStyleInHeader
		switch o.AuthStyle {
		case "", "basic":
		case "body":
			style = oauth2.AuthStyleInParams
		default:
			return requestAuth{}, fmt.Errorf("oauth2 auth_style must be basic or body")
		}
		// No API authorization is attached to token endpoint requests.
		tokenClient := *client
		tokenClient.Jar = nil
		tokenClient.CheckRedirect = noRedirect
		tokenCtx := context.WithValue(ctx, oauth2.HTTPClient, &tokenClient)
		var source oauth2.TokenSource
		var currentRefresh string
		var tokenMu sync.Mutex
		switch o.GrantType {
		case "", "client_credentials":
			if password == "" {
				return requestAuth{}, fmt.Errorf("client_credentials requires client_secret")
			}
			params := url.Values{}
			if o.Audience != "" {
				params.Set("audience", o.Audience)
			}
			conf := clientcredentials.Config{ClientID: id, ClientSecret: password, TokenURL: o.TokenURL, Scopes: o.Scopes, AuthStyle: style, EndpointParams: params}
			source = conf.TokenSource(tokenCtx)
		case "refresh_token":
			if o.RefreshTokenFile != "" && (o.RefreshToken != "" || o.RefreshTokenEnv != "") {
				return requestAuth{}, fmt.Errorf("refresh_token_file is mutually exclusive with refresh_token/refresh_token_env")
			}
			refreshValue := o.RefreshToken
			if o.RefreshTokenFile != "" {
				data, e := os.ReadFile(o.RefreshTokenFile)
				if e != nil {
					return requestAuth{}, fmt.Errorf("cannot read refresh_token_file")
				}
				refreshValue = strings.TrimSpace(string(data))
			}
			refresh, err := secret(refreshValue, o.RefreshTokenEnv, "refresh_token", true)
			if err != nil {
				return requestAuth{}, err
			}
			if o.Audience != "" || len(o.Scopes) > 0 {
				return requestAuth{}, fmt.Errorf("refresh_token does not support audience/scopes overrides; use the original grant")
			}
			conf := oauth2.Config{ClientID: id, ClientSecret: password, Endpoint: oauth2.Endpoint{TokenURL: o.TokenURL, AuthStyle: style}}
			source = conf.TokenSource(tokenCtx, &oauth2.Token{RefreshToken: refresh})
			currentRefresh = refresh
		default:
			return requestAuth{}, fmt.Errorf("oauth2 grant_type must be client_credentials or refresh_token")
		}
		return requestAuth{slots: []string{"header:authorization"}, apply: func(r *http.Request) error {
			if err := r.Context().Err(); err != nil {
				return err
			}
			tokenMu.Lock()
			defer tokenMu.Unlock()
			token, err := source.Token()
			if err != nil {
				return fmt.Errorf("OAuth token acquisition failed")
			}
			if o.RefreshTokenFile != "" && token.RefreshToken != "" && token.RefreshToken != currentRefresh {
				if err := saveRefreshToken(o.RefreshTokenFile, token.RefreshToken); err != nil {
					return err
				}
				currentRefresh = token.RefreshToken
			}
			if token.AccessToken == "" || !httpguts.ValidHeaderFieldValue(token.AccessToken) {
				return fmt.Errorf("OAuth endpoint returned an invalid access token")
			}
			tokenType := token.TokenType
			if tokenType == "" {
				tokenType = "Bearer"
			}
			if !httpguts.ValidHeaderFieldName(tokenType) {
				return fmt.Errorf("OAuth endpoint returned an invalid token type")
			}
			r.Header.Set("Authorization", tokenType+" "+token.AccessToken)
			return nil
		}}, nil
	default:
		return requestAuth{}, fmt.Errorf("unsupported auth type %q (use none, bearer, basic, api_key, custom, oauth2, or mtls)", c.Type)
	}
}

func validateHeader(name, value string) error {
	if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) {
		return fmt.Errorf("invalid authentication header")
	}
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "proxy-authorization":
		return fmt.Errorf("authentication may not set transport/proxy headers")
	}
	return nil
}

func combineAuth(auths ...requestAuth) (requestAuth, error) {
	seen := map[string]bool{}
	slots := []string{}
	for _, a := range auths {
		for _, slot := range a.slots {
			if seen[slot] {
				return requestAuth{}, fmt.Errorf("conflicting authentication destinations")
			}
			seen[slot] = true
			slots = append(slots, slot)
		}
	}
	return requestAuth{slots: slots, apply: func(r *http.Request) error {
		for _, a := range auths {
			if err := a.prepare(r); err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func configuredClient(timeout time.Duration, c TLSConfig) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return nil, fmt.Errorf("TLS cert_file and key_file must be supplied together")
	}
	if c.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("cannot load TLS client certificate/key")
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read TLS ca_file")
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("TLS ca_file contains no usable certificates")
		}
		tlsConfig.RootCAs = roots
	}
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: noRedirect}, nil
}

// Match named credentials to the OpenAPI security alternatives. An empty
// alternative allows anonymous access; keys in one alternative are combined.
func operationAuth(doc *openapi3.T, op *openapi3.Operation, named map[string]requestAuth, configs map[string]AuthConfig) (requestAuth, error) {
	requirements := doc.Security
	if op.Security != nil {
		requirements = *op.Security
	}
	if len(requirements) == 0 {
		return requestAuth{}, nil
	}
	for _, alternative := range requirements {
		names := make([]string, 0, len(alternative))
		for name := range alternative {
			names = append(names, name)
		}
		sort.Strings(names)
		auths := []requestAuth{}
		matched := true
		for _, name := range names {
			auth, ok := named[name]
			if !ok {
				matched = false
				break
			}
			if doc.Components == nil || doc.Components.SecuritySchemes[name] == nil || doc.Components.SecuritySchemes[name].Value == nil {
				return requestAuth{}, fmt.Errorf("undefined security scheme %q", name)
			}
			scheme := doc.Components.SecuritySchemes[name].Value
			cfg := configs[name]
			if err := matchScheme(scheme, cfg); err != nil {
				matched = false
				break
			}
			auths = append(auths, auth)
		}
		if matched {
			return combineAuth(auths...)
		}
	}
	return requestAuth{}, fmt.Errorf("no configured credentials satisfy this operation's OpenAPI security requirements")
}

func matchScheme(s *openapi3.SecurityScheme, c AuthConfig) error {
	kind := strings.ToLower(c.Type)
	switch s.Type {
	case "apiKey":
		if kind == "api_key" && c.In == s.In && c.Name == s.Name {
			return nil
		}
	case "http":
		if strings.EqualFold(s.Scheme, "basic") && kind == "basic" {
			return nil
		}
		if strings.EqualFold(s.Scheme, "bearer") && (kind == "bearer" || kind == "oauth2") {
			return nil
		}
		if kind == "custom" {
			return nil
		}
	case "mutualTLS":
		if kind == "mtls" {
			return nil
		}
	case "oauth2", "openIdConnect":
		if kind == "bearer" || kind == "oauth2" {
			return nil
		}
	}
	return fmt.Errorf("credentials do not match declared security scheme")
}

// Persist rotating refresh credentials only to an explicitly configured file.
func saveRefreshToken(path, value string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".api-to-mcp-token-*")
	if err != nil {
		return fmt.Errorf("cannot persist rotated refresh token")
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err = file.WriteString(value + "\n"); err != nil {
		file.Close()
		return fmt.Errorf("cannot persist rotated refresh token")
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("cannot persist rotated refresh token")
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("cannot persist rotated refresh token")
	}
	if err = os.Rename(temp, path); err != nil {
		return fmt.Errorf("cannot persist rotated refresh token")
	}
	return nil
}
