package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"samstarter-agentapi-go/internal/httpapi"
	"samstarter-agentapi-go/internal/store"
)

func main() {
	connectionString := firstEnvironment("ConnectionStrings__DefaultConnection", "SAMSTARTER_DB_CONNECTION")
	if connectionString == "" {
		log.Fatal("ConnectionStrings__DefaultConnection is required")
	}
	backend, err := store.Open(connectionString)
	if err != nil {
		log.Fatalf("configure database: %v", err)
	}
	defer backend.Close()

	address := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if address == "" {
		address = ":8080"
	}
	requireEnrollment := true
	if value := strings.TrimSpace(os.Getenv("AGENT_REQUIRE_ENROLLMENT")); strings.EqualFold(value, "false") {
		requireEnrollment = false
	}
	server := &http.Server{
		Addr:              address,
		Handler:           httpapi.NewWithEnrollment(backend, requireEnrollment),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("Agent API listening on %s", address)
		serverErrors <- server.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go runNoncePurge(ctx, backend)
	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve Agent API: %v", err)
		}
	case <-ctx.Done():
		shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownContext); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
}

const (
	noncePurgeInterval = 5 * time.Minute
	nonceRetention     = 10 * time.Minute
	noncePurgeTimeout  = time.Minute
)

type noncePurger interface {
	PurgeAgentRequestNonces(context.Context, time.Time) error
}

func runNoncePurge(ctx context.Context, backend noncePurger) {
	ticker := time.NewTicker(noncePurgeInterval)
	defer ticker.Stop()

	for {
		purgeContext, cancel := context.WithTimeout(ctx, noncePurgeTimeout)
		err := backend.PurgeAgentRequestNonces(purgeContext, time.Now().UTC().Add(-nonceRetention))
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("purge expired agent request nonces: %v", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func firstEnvironment(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}
