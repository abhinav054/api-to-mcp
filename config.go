package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readConfig(path string) (Config, error) {
	var config Config
	file, err := os.Open(path)
	if err != nil {
		return config, fmt.Errorf("cannot open configuration file")
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, maxBytes+1))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&config); err != nil {
		return config, fmt.Errorf("invalid configuration JSON or unknown field")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return config, fmt.Errorf("configuration must contain exactly one JSON object")
	}
	return config, nil
}

func newConfiguredServer(ctx context.Context, c Config, timeout time.Duration) (*mcp.Server, int, error) {
	if timeout <= 0 {
		return nil, 0, fmt.Errorf("timeout must be positive")
	}
	apiClient, err := configuredClient(timeout, c.TLS)
	if err != nil {
		return nil, 0, fmt.Errorf("API TLS: %w", err)
	}
	specClient, err := configuredClient(timeout, c.SpecTLS)
	if err != nil {
		return nil, 0, fmt.Errorf("spec TLS: %w", err)
	}
	if c.AuthToken != "" {
		if c.Auth != nil || len(c.SecurityAuth) > 0 {
			return nil, 0, fmt.Errorf("auth_token cannot be combined with auth or security_auth")
		}
		c.Auth = &AuthConfig{Type: "bearer", Token: c.AuthToken}
		// Preserve the historical shared token behavior. New structured auth is
		// API-only; spec_auth opts into authentication on the documentation host.
		if c.SpecAuth == nil {
			c.SpecAuth = &AuthConfig{Type: "bearer", Token: c.AuthToken}
		}
	}
	if len(c.SecurityAuth) > 0 && (c.Auth != nil || len(c.AdditionalAuth) > 0) {
		return nil, 0, fmt.Errorf("security_auth cannot be combined with global auth/additional_auth")
	}
	apiAuth := requestAuth{}
	specAuth := requestAuth{}
	if c.Auth != nil {
		apiAuth, err = compileAuth(ctx, *c.Auth, apiClient)
		if err != nil {
			return nil, 0, fmt.Errorf("API auth: %w", err)
		}
	}
	combined := []requestAuth{apiAuth}
	for i, config := range c.AdditionalAuth {
		auth, e := compileAuth(ctx, config, apiClient)
		if e != nil {
			return nil, 0, fmt.Errorf("additional_auth[%d]: %w", i, e)
		}
		combined = append(combined, auth)
	}
	apiAuth, err = combineAuth(combined...)
	if err != nil {
		return nil, 0, err
	}
	if c.SpecAuth != nil {
		specAuth, err = compileAuth(ctx, *c.SpecAuth, specClient)
		if err != nil {
			return nil, 0, fmt.Errorf("spec auth: %w", err)
		}
	}
	named := map[string]requestAuth{}
	for name, config := range c.SecurityAuth {
		auth, e := compileAuth(ctx, config, apiClient)
		if e != nil {
			return nil, 0, fmt.Errorf("security_auth %s: %w", name, e)
		}
		named[name] = auth
	}
	return newServerWithAuth(ctx, c.SpecURL, c.BaseURL, apiAuth, specAuth, named, c.SecurityAuth, apiClient, specClient)
}
