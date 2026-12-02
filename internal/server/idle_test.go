package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"poddy/internal/auth"
	"poddy/internal/k8s"
)

func setRunningPod(t *testing.T, s *Server, name string, started time.Time) {
	t.Helper()
	ctx := context.Background()
	pod, err := s.Workspaces.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	pod.Status.Phase = corev1.PodRunning
	pod.Status.StartTime = &metav1.Time{Time: started}
	if _, err := s.Workspaces.Client.CoreV1().Pods("poddy").UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileIdleStopsInactiveWorkspace(t *testing.T) {
	s := newTestServer("")
	ctx := context.Background()
	now := time.Now()
	if _, err := s.Workspaces.Create(ctx, k8s.CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	minutes := 30
	if _, err := s.Workspaces.SetIdleTimeout(ctx, "app", &minutes); err != nil {
		t.Fatal(err)
	}
	setRunningPod(t, s, "app", now.Add(-time.Hour))

	if err := s.ReconcileIdle(ctx, now); err != nil {
		t.Fatal(err)
	}
	ws, err := s.Workspaces.GetWorkspace(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Phase != "Stopped" {
		t.Fatalf("phase = %q, want Stopped", ws.Phase)
	}
}

func TestReconcileIdleKeepsFreshPresence(t *testing.T) {
	s := newTestServer("")
	ctx := context.Background()
	now := time.Now()
	if _, err := s.Workspaces.Create(ctx, k8s.CreateRequest{Name: "app"}); err != nil {
		t.Fatal(err)
	}
	minutes := 30
	if _, err := s.Workspaces.SetIdleTimeout(ctx, "app", &minutes); err != nil {
		t.Fatal(err)
	}
	setRunningPod(t, s, "app", now.Add(-time.Hour))
	if err := s.Access.SetPresence(ctx, "app", "session-1", k8s.Presence{
		Actor:    "alice@example.com",
		Kind:     "desktop",
		Since:    now.Add(-time.Minute),
		LastSeen: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.ReconcileIdle(ctx, now); err != nil {
		t.Fatal(err)
	}
	ws, err := s.Workspaces.GetWorkspace(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Phase != "Running" {
		t.Fatalf("phase = %q, want Running", ws.Phase)
	}
}

func TestUpdateWorkspaceIdleAPI(t *testing.T) {
	s := newRBACServer(t, rbacTestConfig())
	alice := sessionFor(t, s, auth.User{Username: "alice", Email: "alice@example.com"})
	if rec := requestAs(t, s, alice, http.MethodPost, "/api/workspaces", map[string]any{"name": "alice-ws", "template": "base"}); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec := requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/idle", map[string]any{"minutes": 45})
	if rec.Code != http.StatusOK {
		t.Fatalf("idle update = %d, body = %s", rec.Code, rec.Body.String())
	}
	var ws k8s.Workspace
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 45 {
		t.Fatalf("idle timeout = %+v", ws.IdleTimeoutMinutes)
	}

	rec = requestAs(t, s, alice, http.MethodGet, "/api/workspaces/alice-ws", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("details = %d, body = %s", rec.Code, rec.Body.String())
	}
	var details map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &details); err != nil {
		t.Fatal(err)
	}
	if details["idleTimeoutMinutes"] != float64(45) {
		t.Fatalf("details idle timeout = %#v", details["idleTimeoutMinutes"])
	}

	rec = requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/idle", map[string]any{"minutes": 0})
	if rec.Code != http.StatusOK {
		t.Fatalf("keep running = %d, body = %s", rec.Code, rec.Body.String())
	}
	ws = k8s.Workspace{}
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes == nil || *ws.IdleTimeoutMinutes != 0 {
		t.Fatalf("keep running idle timeout = %+v", ws.IdleTimeoutMinutes)
	}

	rec = requestAs(t, s, alice, http.MethodPut, "/api/workspaces/alice-ws/idle", map[string]any{"minutes": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("idle clear = %d, body = %s", rec.Code, rec.Body.String())
	}
	ws = k8s.Workspace{}
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if ws.IdleTimeoutMinutes != nil {
		t.Fatalf("cleared idle timeout = %+v", ws.IdleTimeoutMinutes)
	}
}
