package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"poddy/internal/auth"
)

func TestWorkspaceParametersAPI(t *testing.T) {
	s := newRBACServer(t, rbacTestConfig())
	alice := sessionFor(t, s, auth.User{Username: "alice", Email: "alice@example.com"})
	bob := sessionFor(t, s, auth.User{Username: "bob", Email: "bob@example.com"})

	rec := requestAs(t, s, alice, http.MethodPost, "/api/workspaces", map[string]any{
		"name":       "alice-ws",
		"template":   "base",
		"parameters": map[string]string{"gpu": "1"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body.String())
	}

	if rec := requestAs(t, s, bob, http.MethodPut, "/api/workspaces/alice-ws/parameters", map[string]any{
		"parameters": map[string]string{"gpu": "2"},
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("bob update = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/parameters", map[string]any{
		"parameters": map[string]string{"gpu": "2"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d, body = %s", rec.Code, rec.Body.String())
	}
	var ws map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws["gpu"] != "2" {
		t.Fatalf("updated workspace = %+v", ws)
	}

	rec = requestAs(t, s, alice, http.MethodGet, "/api/workspaces/alice-ws", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("details = %d, body = %s", rec.Code, rec.Body.String())
	}
	var details map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &details); err != nil {
		t.Fatal(err)
	}
	parameters, ok := details["parameters"].(map[string]any)
	if !ok || parameters["gpu"] != "2" {
		t.Fatalf("details parameters = %+v", details["parameters"])
	}
	templateParameters, ok := details["templateParameters"].([]any)
	if !ok || len(templateParameters) == 0 {
		t.Fatalf("details template parameters = %+v", details["templateParameters"])
	}

	if rec := requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/parameters", map[string]any{
		"parameters": map[string]string{"missing": "1"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown parameter = %d, body = %s", rec.Code, rec.Body.String())
	}
}
