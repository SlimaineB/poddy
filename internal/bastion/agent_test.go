package bastion

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"poddy/internal/k8s"
	"poddy/internal/tunnel"
)

func agentTestManager() *k8s.Manager {
	return &k8s.Manager{
		Client: fake.NewClientset(
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:        k8s.PodName("demo"),
					Namespace:   "poddy",
					Labels:      map[string]string{"poddy.io/workspace": "demo"},
					Annotations: map[string]string{"poddy.io/owner": "alice"},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning},
			},
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:        k8s.PodName("stopped"),
					Namespace:   "poddy",
					Labels:      map[string]string{"poddy.io/workspace": "stopped"},
					Annotations: map[string]string{"poddy.io/owner": "alice"},
				},
				Status: corev1.PodStatus{Phase: corev1.PodPending},
			},
		),
		Namespace: "poddy",
	}
}

func TestWorkspaceAgentHandlerRejectsInvalidRequests(t *testing.T) {
	signer := tunnel.NewTokenSigner("test-key")
	handler := WorkspaceAgentHandler(agentTestManager(), tunnel.NewBroker(signer), nil)
	token := func(workspace, owner string) string {
		value, _, err := signer.SignAgent(workspace, owner, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	tests := []struct {
		name     string
		token    string
		header   map[string]string
		wantCode int
	}{
		{name: "missing token", wantCode: http.StatusUnauthorized},
		{name: "workspace mismatch", token: token("demo", "alice"), header: map[string]string{"X-Poddy-Agent-Workspace": "other"}, wantCode: http.StatusForbidden},
		{name: "unknown workspace", token: token("ghost", "alice"), wantCode: http.StatusNotFound},
		{name: "owner mismatch", token: token("demo", "bob"), wantCode: http.StatusForbidden},
		{name: "workspace not running", token: token("stopped", "alice"), wantCode: http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			for key, value := range tt.header {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
		})
	}
}

func TestWorkspaceAgentHandlerAcceptsRunningWorkspace(t *testing.T) {
	signer := tunnel.NewTokenSigner("test-key")
	var mu sync.Mutex
	var events []string
	handler := WorkspaceAgentHandler(agentTestManager(), tunnel.NewBroker(signer), func(workspace, owner, sourceIP, action, outcome, message string) {
		mu.Lock()
		events = append(events, action+":"+outcome)
		mu.Unlock()
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	token, _, err := signer.SignAgent("demo", "alice", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), header)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		count := len(events)
		mu.Unlock()
		if count >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 || events[0] != "ssh.agent.connect:success" || !strings.HasPrefix(events[1], "ssh.agent.disconnect:") {
		t.Fatalf("events = %v, want connect and disconnect", events)
	}
}
