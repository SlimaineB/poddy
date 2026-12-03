package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeForward(t *testing.T) {
	tests := map[string]string{
		"8080:80":           "8080:127.0.0.1:80",
		"8080:localhost:80": "8080:localhost:80",
		"127.0.0.1:8080:80": "127.0.0.1:8080:80",
	}
	for input, want := range tests {
		got, err := normalizeForward(input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if got != want {
			t.Fatalf("%s: got %q want %q", input, got, want)
		}
	}
	for _, input := range []string{"", "8080", "a:b:c:d"} {
		if _, err := normalizeForward(input); err == nil {
			t.Fatalf("%q accepted", input)
		}
	}
}

func TestGenerateCLIConfig(t *testing.T) {
	portal := cliPortalConfig{
		SSHEnabled: true,
		SSHHost:    "ssh.example.com",
		SSHPort:    "2222",
	}
	text := generateCLIConfig(portal, "/home/alice/.ssh/poddy_ed25519", []cliWorkspace{{
		Name:          "app",
		WorkspaceUser: "alice",
	}})
	for _, want := range []string{
		"Host poddy-ssh-app\n    User alice",
		"Host poddy-ssh-*",
		"ProxyCommand ssh -W %h:%p poddy-portal-",
		"HostName ssh.example.com",
		"Port 2222",
		"IdentityFile /home/alice/.ssh/poddy_ed25519",
		"StrictHostKeyChecking accept-new",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("config does not contain %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "Host poddy-ssh-app") > strings.Index(text, "Host poddy-ssh-*") {
		t.Fatalf("workspace-specific host must precede the wildcard:\n%s", text)
	}
	if strings.Contains(text, "StrictHostKeyChecking no") || strings.Contains(text, "UserKnownHostsFile /dev/null") {
		t.Fatalf("config disables host key verification:\n%s", text)
	}
}

func TestCLISlug(t *testing.T) {
	if got := cliSlug("EU West/1"); got != "eu-west-1" {
		t.Fatalf("slug = %q", got)
	}
}

func TestInstallManagedConfigIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("Host existing\n  User dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installManagedConfig(path, "Host poddy-ssh-*\n  User dev\n"); err != nil {
		t.Fatal(err)
	}
	if err := installManagedConfig(path, "Host poddy-ssh-*\n  User dev\n"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Count(got, "# >>> poddy:cli") != 1 {
		t.Fatalf("managed block duplicated:\n%s", got)
	}
	if !strings.Contains(got, "Host existing") {
		t.Fatalf("existing config removed:\n%s", got)
	}
}

func TestCLISSHArgs(t *testing.T) {
	args := cliSSHArgs("ssh.example.com", "2222", "/home/alice/.ssh/key", "demo", "dev", false, "")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"ProxyCommand=ssh -W %h:%p -p 2222 -i /home/alice/.ssh/key",
		"dev@poddy-ssh-demo",
		"StrictHostKeyChecking=accept-new",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args do not contain %q: %v", want, args)
		}
	}
	if strings.Contains(joined, "StrictHostKeyChecking=no") || strings.Contains(joined, "UserKnownHostsFile=") {
		t.Fatalf("args disable host key verification: %v", args)
	}
}

func TestPKCEChallenge(t *testing.T) {
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := pkceChallenge(verifier); got != challenge {
		t.Fatalf("challenge = %q want %q", got, challenge)
	}
}

func TestRunCLILogoutRevokesToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		if r.Method != http.MethodPost || r.URL.Path != "/api/cli/logout" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"revoked":true}`))
	}))
	defer server.Close()

	if err := saveCLISettings(cliSettings{PortalURL: server.URL, Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLILogout(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if authorization != "Bearer secret" {
		t.Fatalf("authorization = %q", authorization)
	}
	path, err := cliConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config still exists: %v", err)
	}
}

func TestCLIRequestRetriesDrainingPortal(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "draining", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := cliRequest[map[string]bool](ctx, cliSettings{PortalURL: server.URL}, http.MethodGet, "/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out["ok"] {
		t.Fatalf("out = %v", out)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

func TestCLIRequestDoesNotRetryClientErrors(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := cliRequest[map[string]bool](ctx, cliSettings{PortalURL: server.URL}, http.MethodGet, "/api/me", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	var statusErr *cliHTTPError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}
