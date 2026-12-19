package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	configPath := flag.String("config", "", "JSON configuration file")
	spec := flag.String("spec-url", os.Getenv("OPENAPI_SPEC_URL"), "OpenAPI JSON/YAML URL (required)")
	base := flag.String("base-url", os.Getenv("OPENAPI_BASE_URL"), "API base URL override; defaults to spec servers[0]")
	token := flag.String("auth-token", os.Getenv("OPENAPI_AUTH_TOKEN"), "Bearer token (prefer OPENAPI_AUTH_TOKEN)")
	timeout := flag.Duration("timeout", 30*time.Second, "HTTP request timeout")
	flag.Parse()
	if *configPath != "" {
		data, err := os.ReadFile(*configPath)
		if err != nil {
			log.Fatal(err)
		}
		var config struct {
			SpecURL   string `json:"spec_url"`
			BaseURL   string `json:"base_url"`
			AuthToken string `json:"auth_token"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&config); err != nil {
			log.Fatalf("invalid config: %v", err)
		}
		visited := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if !visited["spec-url"] && os.Getenv("OPENAPI_SPEC_URL") == "" {
			*spec = config.SpecURL
		}
		if !visited["base-url"] && os.Getenv("OPENAPI_BASE_URL") == "" {
			*base = config.BaseURL
		}
		if !visited["auth-token"] && os.Getenv("OPENAPI_AUTH_TOKEN") == "" {
			*token = config.AuthToken
		}
	}
	if *spec == "" || *timeout <= 0 {
		log.Fatal("--spec-url is required and --timeout must be positive")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Never forward credentials to a redirect target.
	client := &http.Client{Timeout: *timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	server, count, err := newServer(ctx, *spec, *base, *token, client)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "api-mcp: registered %d tools\n", count)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
