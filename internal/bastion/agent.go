package bastion

import (
	"log"
	"net"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"poddy/internal/k8s"
	"poddy/internal/tunnel"
)

func (b *Bastion) AgentHandler() http.Handler {
	workspace := WorkspaceAgentHandler(b.Manager, b.Broker, func(workspace, owner, sourceIP, action, outcome, message string) {
		b.recordEvent(workspace, owner, "workspace", sourceIP, action, outcome, message)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/dial" {
			b.handleInternalDial(w, r)
			return
		}
		if b.Draining() {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "draining", http.StatusServiceUnavailable)
			return
		}
		workspace.ServeHTTP(w, r)
	})
}

// WorkspaceAgentHandler serves the outbound workspace-agent tunnel. Region
// managers use it to run the agent broker without an SSH listener.
func WorkspaceAgentHandler(manager *k8s.Manager, broker *tunnel.Broker, record func(workspace, owner, sourceIP, action, outcome, message string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broker == nil {
			http.Error(w, "agent tunnel is not configured", http.StatusNotFound)
			return
		}
		claims, err := broker.Authenticate(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if header := strings.TrimSpace(r.Header.Get("X-Poddy-Agent-Workspace")); header != "" && header != claims.Workspace {
			http.Error(w, "workspace mismatch", http.StatusForbidden)
			return
		}
		pod, err := manager.Get(r.Context(), claims.Workspace)
		if err != nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		if !strings.EqualFold(k8s.Owner(pod), claims.Owner) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if pod.Status.Phase != corev1.PodRunning {
			http.Error(w, "workspace is not running", http.StatusConflict)
			return
		}

		sourceIP := remoteIP(r.RemoteAddr)
		logEvent := func(action, outcome, message string) {
			if record != nil {
				record(claims.Workspace, claims.Owner, sourceIP, action, outcome, message)
			}
		}
		logEvent("ssh.agent.connect", "success", "")
		if err := broker.ServeAgent(w, r, claims); err != nil {
			log.Printf("ssh agent %s: %v", strings.ReplaceAll(strings.ReplaceAll(claims.Workspace, "\n", " "), "\r", " "), strings.ReplaceAll(strings.ReplaceAll(err.Error(), "\n", " "), "\r", " "))
			logEvent("ssh.agent.disconnect", "error", err.Error())
			return
		}
		logEvent("ssh.agent.disconnect", "success", "")
	})
}

func remoteIP(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	return host
}

func (b *Bastion) handleInternalDial(w http.ResponseWriter, r *http.Request) {
	tunnel.ServeDial(w, r, b.InternalKey, b.Broker, b.RegionBroker)
}
