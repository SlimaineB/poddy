package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"poddy/internal/auth"
	"poddy/internal/externalauth"
	"poddy/internal/templates"
	regiontunnel "poddy/internal/tunnel"
)

func TestExternalAuthEndToEnd(t *testing.T) {
	s, provider := newExternalAuthTestServer(t)
	session := sessionFor(t, s, auth.User{Subject: "sub-1", Username: "alice", Email: "alice@example.com"})

	rec := requestAs(t, s, session, http.MethodPost, "/api/workspaces", map[string]string{"name": "alice-extws-unconnected", "template": "ext"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create without connection: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	unconnectedPod, err := s.Workspaces.Get(context.Background(), "alice-extws-unconnected")
	if err != nil {
		t.Fatal(err)
	}
	unconnectedEnv := envMap(unconnectedPod)
	if _, ok := unconnectedEnv["MOCK_TOKEN"]; ok {
		t.Fatalf("unconnected workspace received external auth env: %+v", unconnectedEnv)
	}
	if unconnectedEnv["PODDY_EXTERNAL_AUTH_IDS"] != "mock" || unconnectedEnv["PODDY_PORTAL_URL"] != "http://portal.example" || unconnectedEnv["PODDY_WORKSPACE_NAME"] != "alice-extws-unconnected" {
		t.Fatalf("unconnected workspace missing dynamic auth env: %+v", unconnectedEnv)
	}

	rec = requestAs(t, s, session, http.MethodGet, "/api/external-auth?ids=mock", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"authenticated":false`) {
		t.Fatalf("expected disconnected provider: %s", rec.Body.String())
	}

	rec = requestAs(t, s, session, http.MethodGet, "/external-auth/mock/login?next=%2F", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(location.String(), provider.URL+"/auth?") {
		t.Fatalf("location = %q", location.String())
	}
	var flowCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == externalAuthCookie {
			flowCookie = cookie
		}
	}
	if flowCookie == nil || flowCookie.Value == "" {
		t.Fatalf("flow cookie not set: %+v", rec.Result().Cookies())
	}

	callback := httptest.NewRequest(http.MethodGet, "/external-auth/mock/callback?code=good-code&state="+url.QueryEscape(location.Query().Get("state")), nil)
	callback.AddCookie(session)
	callback.AddCookie(flowCookie)
	callbackRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(callbackRec, callback)
	if callbackRec.Code != http.StatusSeeOther {
		t.Fatalf("callback status = %d, body = %s", callbackRec.Code, callbackRec.Body.String())
	}

	rec = requestAs(t, s, session, http.MethodGet, "/api/external-auth?ids=mock", nil)
	if !strings.Contains(rec.Body.String(), `"authenticated":true`) {
		t.Fatalf("expected connected provider: %s", rec.Body.String())
	}

	rec = requestAs(t, s, session, http.MethodPost, "/api/workspaces", map[string]string{"name": "alice-extws", "template": "ext"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create after connection: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	pod, err := s.Workspaces.Get(context.Background(), "alice-extws")
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(pod)
	if env["MOCK_TOKEN"] != "ext-access" || env["PODDY_EXTERNAL_AUTH_MOCK_TOKEN"] != "ext-access" {
		t.Fatalf("external auth env = %+v", env)
	}
	if env["PODDY_PORTAL_URL"] != "http://portal.example" || env["PODDY_WORKSPACE_NAME"] != "alice-extws" {
		t.Fatalf("workspace env = %+v", env)
	}
	if env["GIT_ASKPASS"] != "/usr/local/bin/poddy-git-askpass" || env["GIT_TERMINAL_PROMPT"] != "0" {
		t.Fatalf("git env = %+v", env)
	}
	owner := pod.Annotations["poddy.io/owner"]
	workspaceToken, _, err := s.AgentSigner.SignAgent("alice-extws", owner, time.Hour)
	if err != nil || workspaceToken == "" {
		t.Fatalf("agent token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/external-auth/mock/token", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	tokenRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(tokenRec, req)
	if tokenRec.Code != http.StatusOK {
		t.Fatalf("token status = %d, body = %s", tokenRec.Code, tokenRec.Body.String())
	}
	var tokenBody struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody); err != nil {
		t.Fatal(err)
	}
	if tokenBody.AccessToken != "ext-access" {
		t.Fatalf("token = %+v", tokenBody)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/external-auth/env", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	envRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(envRec, req)
	if envRec.Code != http.StatusOK {
		t.Fatalf("env status = %d, body = %s", envRec.Code, envRec.Body.String())
	}
	var envBody struct {
		Env     map[string]string `json:"env"`
		Missing []string          `json:"missing"`
	}
	if err := json.Unmarshal(envRec.Body.Bytes(), &envBody); err != nil {
		t.Fatal(err)
	}
	if envBody.Env["MOCK_TOKEN"] != "ext-access" || envBody.Env["PODDY_EXTERNAL_AUTH_MOCK_TOKEN"] != "ext-access" {
		t.Fatalf("env = %+v", envBody)
	}
	if len(envBody.Missing) != 0 {
		t.Fatalf("missing = %+v", envBody.Missing)
	}

	for prompt, want := range map[string]string{
		"Username for 'https://git.example.com':": "oauth2\n",
		"Password for 'https://git.example.com':": "ext-access\n",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/git-askpass?prompt="+url.QueryEscape(prompt), nil)
		req.Header.Set(workspaceAuthHeader, workspaceToken)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("askpass %q: status = %d, body = %s", prompt, rec.Code, rec.Body.String())
		}
		if rec.Body.String() != want {
			t.Fatalf("askpass %q = %q, want %q", prompt, rec.Body.String(), want)
		}
	}

	rec = requestAs(t, s, session, http.MethodPost, "/api/external-auth/mock/disconnect", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/workspaces/alice-extws/external-auth/mock/login", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	loginRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(loginRec, req)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("CLI login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginBody struct {
		Provider string `json:"provider"`
		LoginURL string `json:"loginUrl"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginBody); err != nil {
		t.Fatal(err)
	}
	if loginBody.Provider != "mock" {
		t.Fatalf("CLI provider = %q", loginBody.Provider)
	}
	loginURL, err := url.Parse(loginBody.LoginURL)
	if err != nil {
		t.Fatal(err)
	}
	if loginURL.Scheme != "http" || loginURL.Host != "portal.example" || loginURL.Path != "/external-auth/mock/cli" {
		t.Fatalf("CLI login URL = %q", loginBody.LoginURL)
	}

	unauthRec := request(t, s, http.MethodGet, loginURL.RequestURI(), nil)
	if unauthRec.Code != http.StatusSeeOther {
		t.Fatalf("unauthenticated CLI login status = %d, body = %s", unauthRec.Code, unauthRec.Body.String())
	}
	if loc := unauthRec.Header().Get("Location"); !strings.HasPrefix(loc, "/oidc/login?next=") {
		t.Fatalf("unauthenticated CLI login redirect = %q", loc)
	}

	cliRec := requestAs(t, s, session, http.MethodGet, loginURL.RequestURI(), nil)
	if cliRec.Code != http.StatusSeeOther {
		t.Fatalf("CLI browser status = %d, body = %s", cliRec.Code, cliRec.Body.String())
	}
	providerURL, err := url.Parse(cliRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(providerURL.String(), provider.URL+"/auth?") {
		t.Fatalf("CLI provider location = %q", providerURL.String())
	}
	var cliFlowCookie *http.Cookie
	for _, cookie := range cliRec.Result().Cookies() {
		if cookie.Name == externalAuthCookie {
			cliFlowCookie = cookie
		}
	}
	if cliFlowCookie == nil || cliFlowCookie.Value == "" {
		t.Fatalf("CLI flow cookie not set: %+v", cliRec.Result().Cookies())
	}

	callback = httptest.NewRequest(http.MethodGet, "/external-auth/mock/callback?code=good-code&state="+url.QueryEscape(providerURL.Query().Get("state")), nil)
	callback.AddCookie(session)
	callback.AddCookie(cliFlowCookie)
	callbackRec = httptest.NewRecorder()
	s.Handler().ServeHTTP(callbackRec, callback)
	if callbackRec.Code != http.StatusSeeOther {
		t.Fatalf("CLI callback status = %d, body = %s", callbackRec.Code, callbackRec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/external-auth/mock/token", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	tokenRec = httptest.NewRecorder()
	s.Handler().ServeHTTP(tokenRec, req)
	if tokenRec.Code != http.StatusOK {
		t.Fatalf("CLI token status = %d, body = %s", tokenRec.Code, tokenRec.Body.String())
	}
	if err := json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody); err != nil {
		t.Fatal(err)
	}
	if tokenBody.AccessToken != "ext-access" {
		t.Fatalf("CLI token = %+v", tokenBody)
	}

	if err := s.Access.Share(context.Background(), "alice-extws", "bob", "alice"); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/external-auth/mock/token", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	sharedRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(sharedRec, req)
	if sharedRec.Code != http.StatusForbidden {
		t.Fatalf("shared workspace token status = %d, body = %s", sharedRec.Code, sharedRec.Body.String())
	}
	if err := s.Access.Unshare(context.Background(), "alice-extws", "bob"); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/workspaces/alice-extws/external-auth/mock/token", nil)
	req.Header.Set(workspaceAuthHeader, workspaceToken)
	unsharedRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(unsharedRec, req)
	if unsharedRec.Code != http.StatusOK {
		t.Fatalf("unshared workspace token status = %d, body = %s", unsharedRec.Code, unsharedRec.Body.String())
	}
}

func newExternalAuthTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	s, _ := newOIDCTestServer(t)

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.Form.Get("code") != "good-code" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "ext-access",
			"refresh_token": "ext-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(provider.Close)

	catalog, err := templates.LoadSources([]templates.Source{{
		Name: "ext",
		Template: []byte(`name: ext
displayName: External
image: poddy/workspace:latest
externalAuth:
  - id: mock
    env: [MOCK_TOKEN]
`),
		Pod: []byte(`apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      image: {{ .Image | quote }}
`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	s.Workspaces.Templates = catalog

	providers, err := externalauth.ParseProviders([]string{
		"PODDY_EXTERNAL_AUTH_0_ID=mock",
		"PODDY_EXTERNAL_AUTH_0_TYPE=oidc",
		"PODDY_EXTERNAL_AUTH_0_CLIENT_ID=client",
		"PODDY_EXTERNAL_AUTH_0_CLIENT_SECRET=secret",
		"PODDY_EXTERNAL_AUTH_0_AUTH_URL=" + provider.URL + "/auth",
		"PODDY_EXTERNAL_AUTH_0_TOKEN_URL=" + provider.URL + "/token",
		"PODDY_EXTERNAL_AUTH_0_REGEX=^https://git\\.example\\.com(/.*)?$",
		"PODDY_EXTERNAL_AUTH_0_SCOPES=repo",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := externalauth.NewStore(s.Workspaces.Client, "poddy", "ext-tokens", "key")
	manager := externalauth.NewManager(providers, store, "key")
	s.ExternalAuth = manager
	s.ExternalAuthURL = "http://portal.example"
	s.ExternalAuthRedirectBase = "http://portal.example"
	s.Workspaces.ExternalAuth = func(ctx context.Context, owner, workspace, portalURL string, requirements []templates.ExternalAuth) (map[string]string, error) {
		env, err := manager.Prepare(ctx, owner, requirements)
		if err != nil {
			var required *externalauth.AuthRequiredError
			if errors.As(err, &required) {
				return env, nil
			}
			return nil, err
		}
		return env, nil
	}
	s.AgentSigner = regiontunnel.NewTokenSigner("agent-key")
	return s, provider
}

func envMap(pod *corev1.Pod) map[string]string {
	out := map[string]string{}
	for _, container := range pod.Spec.Containers {
		if container.Name != "workspace" {
			continue
		}
		for _, env := range container.Env {
			out[env.Name] = env.Value
		}
	}
	return out
}
