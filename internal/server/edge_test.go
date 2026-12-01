package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"poddy/internal/auth"
	"poddy/internal/region"
)

func TestEdgeRouteForPath(t *testing.T) {
	tests := []struct {
		path  string
		route string
		port  int
	}{
		{"/ws", region.EdgeRouteTerminal, 0},
		{"/api/workspaces/app/code", region.EdgeRouteCode, 0},
		{"/api/workspaces/app/code/", region.EdgeRouteCode, 0},
		{"/api/workspaces/app/code/static/main.js", region.EdgeRouteCode, 0},
		{"/api/workspaces/app/lab/", region.EdgeRouteLab, 0},
		{"/api/workspaces/app/lab/tree", region.EdgeRouteLab, 0},
		{"/api/workspaces/app/ports/8080/", region.EdgeRoutePort, 8080},
		{"/api/workspaces/app", "", 0},
		{"/api/workspaces/app/ports/nope/", "", 0},
	}
	for _, tt := range tests {
		route, port := edgeRouteForPath(tt.path)
		if route != tt.route || port != tt.port {
			t.Fatalf("edgeRouteForPath(%q) = (%q, %d), want (%q, %d)", tt.path, route, port, tt.route, tt.port)
		}
	}
}

func TestHubRedirectsEdgeRoutes(t *testing.T) {
	regionServer := newTestServer("")
	regionServer.RegionMode = true
	regionServer.RegionKey = "shared"
	regionServer.RegionName = "eu"
	backend := httptest.NewServer(regionServer.Handler())
	defer backend.Close()

	registry, err := region.Parse([]byte(
		"regions:\n" +
			"- name: eu\n  url: " + backend.URL + "\n  edgeUrl: https://edge.example\n  key: shared\n  default: true\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	hub := newRBACServer(t, rbacTestConfig())
	hub.Regions = region.NewHub(registry)
	admin := sessionFor(t, hub, auth.User{Username: "admin", Email: "admin@example.com"})

	rec := requestAs(t, hub, admin, http.MethodPost, "/api/workspaces", map[string]any{"name": "app", "region": "eu"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	name := created.Name
	if name == "" {
		name = "app"
	}

	for _, tc := range []struct {
		path  string
		route string
		port  int
	}{
		{"/api/workspaces/" + name + "/code/", region.EdgeRouteCode, 0},
		{"/api/workspaces/" + name + "/lab/", region.EdgeRouteLab, 0},
		{"/api/workspaces/" + name + "/ports/8080/", region.EdgeRoutePort, 8080},
	} {
		rec = requestAs(t, hub, admin, http.MethodGet, tc.path, nil)
		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("%s status = %d, body = %s", tc.path, rec.Code, rec.Body.String())
		}
		target, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if target.Host != "edge.example" || target.Path != tc.path {
			t.Fatalf("%s target = %s", tc.path, target)
		}
		ticket := target.Query().Get("edge")
		if ticket == "" {
			t.Fatalf("%s missing edge ticket", tc.path)
		}
		claims, err := region.VerifyEdgeTicket("shared", ticket)
		if err != nil {
			t.Fatal(err)
		}
		if claims.Region != "eu" || claims.Workspace != name || claims.Route != tc.route || claims.Port != tc.port {
			t.Fatalf("%s claims = %+v", tc.path, claims)
		}
	}
}

func TestWorkspaceEdgeTerminalTicket(t *testing.T) {
	regionServer := newTestServer("")
	regionServer.RegionMode = true
	regionServer.RegionKey = "shared"
	regionServer.RegionName = "eu"
	backend := httptest.NewServer(regionServer.Handler())
	defer backend.Close()

	registry, err := region.Parse([]byte(
		"regions:\n" +
			"- name: eu\n  url: " + backend.URL + "\n  edgeUrl: https://edge.example\n  key: shared\n  default: true\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	hub := newRBACServer(t, rbacTestConfig())
	hub.Regions = region.NewHub(registry)
	admin := sessionFor(t, hub, auth.User{Username: "admin", Email: "admin@example.com"})

	rec := requestAs(t, hub, admin, http.MethodPost, "/api/workspaces", map[string]any{"name": "app", "region": "eu"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	name := created.Name
	if name == "" {
		name = "app"
	}

	rec = requestAs(t, hub, admin, http.MethodGet, "/api/workspaces/"+name+"/edge?kind=terminal", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edge status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		URL    string `json:"url"`
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(payload.URL, "https://edge.example/ws?name="+name) {
		t.Fatalf("url = %q", payload.URL)
	}
	claims, err := region.VerifyEdgeTicket("shared", payload.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Region != "eu" || claims.Workspace != name || claims.Route != region.EdgeRouteTerminal {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestEdgeRequestDesktopIsNotPromotedToCookie(t *testing.T) {
	s := &Server{RegionMode: true, RegionKey: "shared", RegionName: "eu"}
	ticket, err := region.SignEdgeTicket("shared", region.EdgeClaims{
		Region:    "eu",
		Workspace: "app",
		Route:     region.EdgeRouteDesktop,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/desktop/ssh?workspace=app&edge="+url.QueryEscape(ticket), nil)
	rec := httptest.NewRecorder()
	_, handled := s.edgeRequest(rec, req, "app", region.EdgeRouteDesktop, 0)
	if handled {
		t.Fatalf("desktop WebSocket ticket should be served, got status %d", rec.Code)
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("desktop ticket should not redirect, location = %q", rec.Header().Get("Location"))
	}
}

func TestEdgeRequestRejectsWrongWorkspace(t *testing.T) {
	s := &Server{RegionMode: true, RegionKey: "shared", RegionName: "eu"}
	ticket, err := region.SignEdgeTicket("shared", region.EdgeClaims{
		Region:    "eu",
		Workspace: "app",
		Route:     region.EdgeRouteCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/other/code/?edge="+url.QueryEscape(ticket), nil)
	rec := httptest.NewRecorder()
	_, handled := s.edgeRequest(rec, req, "other", region.EdgeRouteCode, 0)
	if !handled || rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, handled = %v", rec.Code, handled)
	}
}

func TestEdgeRequestPromotesBrowserTicketToCookie(t *testing.T) {
	s := &Server{RegionMode: true, RegionKey: "shared", RegionName: "eu"}
	ticket, err := region.SignEdgeTicket("shared", region.EdgeClaims{
		Region:    "eu",
		Workspace: "app",
		Route:     region.EdgeRouteCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/app/code/?edge="+url.QueryEscape(ticket), nil)
	rec := httptest.NewRecorder()
	_, handled := s.edgeRequest(rec, req, "app", region.EdgeRouteCode, 0)
	if !handled || rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, handled = %v", rec.Code, handled)
	}
	if rec.Header().Get("Location") != "/api/workspaces/app/code/" {
		t.Fatalf("location = %q", rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != edgeCookieName(region.EdgeRouteCode, 0) || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %+v", cookies)
	}
}

func TestDesktopPayloadUsesRegionalEdge(t *testing.T) {
	regionServer := newTestServer("")
	regionServer.RegionMode = true
	regionServer.RegionKey = "shared"
	regionServer.RegionName = "eu"
	backend := httptest.NewServer(regionServer.Handler())
	defer backend.Close()

	registry, err := region.Parse([]byte(
		"regions:\n" +
			"- name: eu\n  url: " + backend.URL + "\n  edgeUrl: https://edge.example\n  key: shared\n  default: true\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	hub := desktopTestServer(t)
	hub.Regions = region.NewHub(registry)
	hub.DesktopDial = func(context.Context, string, int) (net.Conn, error) {
		return nil, errors.New("workspace unavailable")
	}
	admin := sessionFor(t, hub, auth.User{Username: "admin", Email: "admin@example.com"})

	rec := requestAs(t, hub, admin, http.MethodPost, "/api/workspaces", map[string]any{"name": "app", "region": "eu"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	name := created.Name
	if name == "" {
		name = "app"
	}

	rec = requestAs(t, hub, admin, http.MethodPost, "/api/workspaces/"+name+"/desktop", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("desktop status = %d, body = %s", rec.Code, rec.Body.String())
	}
	payload := decodeDesktopPayload(t, rec)
	if payload.Transport != "portal" || payload.ConnectAPI != "https://edge.example" || payload.ConnectTicket == "" {
		t.Fatalf("payload = %+v", payload)
	}
	claims, err := region.VerifyEdgeTicket("shared", payload.ConnectTicket)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Region != "eu" || claims.Workspace != name || claims.Route != region.EdgeRouteDesktop {
		t.Fatalf("claims = %+v", claims)
	}
}
