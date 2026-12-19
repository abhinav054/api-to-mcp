package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	configPath := flag.String("config", "", "JSON configuration file")
	spec := flag.String("spec-url", os.Getenv("OPENAPI_SPEC_URL"), "OpenAPI JSON/YAML or API documentation page URL (required)")
	base := flag.String("base-url", os.Getenv("OPENAPI_BASE_URL"), "API base URL override; defaults to spec servers[0]")
	token := flag.String("auth-token", os.Getenv("OPENAPI_AUTH_TOKEN"), "Bearer token (prefer OPENAPI_AUTH_TOKEN)")
	timeout := flag.Duration("timeout", 30*time.Second, "HTTP request timeout")
	flag.Parse()
	config := Config{}
	if *configPath != "" {
		var err error
		config, err = readConfig(*configPath)
		if err != nil {
			log.Fatal(err)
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
	config.SpecURL = *spec
	config.BaseURL = *base
	config.AuthToken = *token
	if *spec == "" || *timeout <= 0 {
		log.Fatal("--spec-url is required and --timeout must be positive")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server, count, err := newConfiguredServer(ctx, config, *timeout)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "api-mcp: registered %d tools\n", count)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
