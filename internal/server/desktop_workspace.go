package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"poddy/internal/k8s"
)

// desktopUpdateWorkspace lets the VS Code extension upgrade or roll back the
// workspace it is connected to without asking the user to reopen the portal.
func (s *Server) desktopUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.Regions == nil && s.Workspaces == nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	var req struct {
		Ticket  string `json:"ticket"`
		Version string `json:"version"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	claims, err := s.verifyDesktopTicket(req.Ticket)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	setAuditTarget(r, claims.Workspace)
	setAuditActor(r, claims.Owner, "user")
	setAuditDetail(r, "version", req.Version)

	if s.Regions != nil {
		regionCfg, info, err := s.Regions.FindWorkspace(r.Context(), claims.Workspace, s.hubAdminIdentity())
		if err != nil {
			writeRegionError(w, err)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(claims.Owner), strings.TrimSpace(info.Owner)) {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		client := s.Regions.Client(regionCfg.Name)
		if client == nil {
			regionUnavailable(w)
			return
		}
		var workspace k8s.Workspace
		err = client.DoJSON(r.Context(), http.MethodPut,
			"/api/workspaces/"+url.PathEscape(claims.Workspace)+"/template",
			s.hubAdminIdentity(),
			map[string]string{"version": req.Version},
			&workspace,
		)
		if err != nil {
			writeRegionError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, workspace)
		return
	}

	if s.Workspaces == nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	current, err := s.Workspaces.GetWorkspace(r.Context(), claims.Workspace)
	if err != nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(claims.Owner), strings.TrimSpace(current.Owner)) {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	workspace, err := s.Workspaces.UpdateTemplate(r.Context(), claims.Workspace, req.Version)
	if apierrors.IsNotFound(err) {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	if err != nil {
		writeK8sError(w, err, http.StatusBadRequest)
		return
	}
	if s.Forwards != nil {
		s.Forwards.Remove(claims.Workspace)
	}
	if s.Local != nil {
		_ = s.Local.RemoveSSHConfig(claims.Workspace)
	}
	s.syncWorkspace(r.Context(), claims.Workspace)
	writeJSON(w, http.StatusOK, workspace)
}
