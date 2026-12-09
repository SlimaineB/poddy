package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"poddy/internal/auth"
	"poddy/internal/templates"
)

func versionedServerCatalog(t *testing.T) *templates.Catalog {
	t.Helper()
	data, err := os.ReadFile("../templates/files/base/template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pod, err := os.ReadFile("../templates/files/base/pod.yaml")
	if err != nil {
		t.Fatal(err)
	}
	replace := func(image string) []byte {
		return []byte(strings.Replace(string(data), "image: ghcr.io/slimaineb/poddy-workspace-base:latest", "image: "+image, 1))
	}
	catalog, err := templates.LoadSources([]templates.Source{
		{Name: "base", Version: "1.0.0", Template: replace("example/base:1"), Pod: pod},
		{Name: "base", Version: "2.0.0", Template: replace("example/base:2"), Pod: pod, Active: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestWorkspaceTemplateUpdateAPI(t *testing.T) {
	s := newRBACServer(t, rbacTestConfig())
	s.Workspaces.Templates = versionedServerCatalog(t)
	alice := sessionFor(t, s, auth.User{Username: "alice", Email: "alice@example.com"})
	bob := sessionFor(t, s, auth.User{Username: "bob", Email: "bob@example.com"})

	if rec := requestAs(t, s, alice, http.MethodPost, "/api/workspaces", map[string]any{"name": "alice-ws", "template": "base"}); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec := requestAs(t, s, alice, http.MethodPost, "/api/workspaces", map[string]any{"name": "alice-old", "template": "base", "templateVersion": "1.0.0"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create old version = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["templateVersion"] != "1.0.0" {
		t.Fatalf("created workspace = %+v", created)
	}
	if rec := requestAs(t, s, alice, http.MethodPost, "/api/workspaces", map[string]any{"name": "alice-bad", "template": "base", "templateVersion": "9.9.9"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("create unknown version = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := requestAs(t, s, bob, http.MethodPut, "/api/workspaces/alice-ws/template", map[string]any{"version": "1.0.0"}); rec.Code != http.StatusNotFound {
		t.Fatalf("bob update = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/template", map[string]any{"version": "1.0.0"})
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d, body = %s", rec.Code, rec.Body.String())
	}
	var ws map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws["templateVersion"] != "1.0.0" || ws["templateActiveVersion"] != "2.0.0" || ws["templateUpdateAvailable"] != true {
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
	versions, ok := details["templateVersions"].([]any)
	if !ok || len(versions) != 2 {
		t.Fatalf("details versions = %+v", details["templateVersions"])
	}

	rec = requestAs(t, s, alice, http.MethodGet, "/api/templates/base/versions", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("versions = %d, body = %s", rec.Code, rec.Body.String())
	}
	var history []templates.VersionInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Version != "2.0.0" || !history[0].Active {
		t.Fatalf("history = %+v", history)
	}
}
