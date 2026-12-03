package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"poddy/internal/config"
)

func TestWaitOIDCRetriesUntilProviderIsReady(t *testing.T) {
	var ready atomic.Bool
	var providerURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 providerURL,
			"authorization_endpoint": providerURL + "/auth",
			"token_endpoint":         providerURL + "/token",
			"jwks_uri":               providerURL + "/keys",
		})
	})
	provider := httptest.NewServer(mux)
	t.Cleanup(provider.Close)
	providerURL = provider.URL

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		ready.Store(true)
	}()

	var failures atomic.Int32
	oidcAuth, err := waitOIDC(ctx, config.Config{
		OIDCIssuer:   providerURL,
		OIDCClientID: "poddy",
	}, func(error) {
		failures.Add(1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if oidcAuth == nil {
		t.Fatal("expected an OIDC client")
	}
	if failures.Load() == 0 {
		t.Fatal("expected at least one failed discovery attempt")
	}
}
