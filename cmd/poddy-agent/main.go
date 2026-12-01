package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"poddy/internal/tunnel"
)

func main() {
	url := flag.String("url", os.Getenv("PODDY_AGENT_URL"), "portal tunnel URL")
	token := flag.String("token", os.Getenv("PODDY_AGENT_TOKEN"), "workspace agent token")
	tokenFile := flag.String("token-file", os.Getenv("PODDY_AGENT_TOKEN_FILE"), "file used to persist a renewed agent token")
	refreshFile := flag.String("refresh-file", os.Getenv("PODDY_AGENT_REFRESH_FILE"), "mounted Secret file refreshed by the control plane")
	workspace := flag.String("workspace", os.Getenv("PODDY_WORKSPACE_NAME"), "workspace name")
	target := flag.String("target", env("PODDY_AGENT_TARGET", "127.0.0.1:22"), "local TCP target")
	insecure := flag.Bool("insecure", os.Getenv("PODDY_AGENT_INSECURE") == "true", "skip TLS verification (development only)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	name := strings.TrimSpace(*workspace)
	if name == "" {
		log.Fatal("workspace name is required")
	}
	if *url == "" {
		log.Fatal("PODDY_AGENT_URL is required")
	}
	log.Printf("workspace agent starting for %s", safe(name))

	health := newAgentHealth()
	healthAddr := env("PODDY_AGENT_HEALTH_ADDR", ":8081")
	go func() {
		if err := health.run(ctx, healthAddr); err != nil && ctx.Err() == nil {
			log.Printf("health server: %v", err)
		}
	}()

	errors := make(chan error, 1)
	agent := tunnel.NewAgent(tunnel.AgentConfig{
		URL:         *url,
		Token:       *token,
		TokenFile:   *tokenFile,
		RefreshFile: *refreshFile,
		Workspace:   name,
		Target:      *target,
		Insecure:    *insecure,
	})
	go func() { errors <- agent.Run(ctx) }()
	health.setReady(true, "")

	select {
	case err := <-errors:
		if err != nil && ctx.Err() == nil {
			log.Fatal(err)
		}
	case <-ctx.Done():
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func safe(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "\n", " "), "\r", " ")
}
