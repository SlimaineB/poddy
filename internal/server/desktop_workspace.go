package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"poddy/internal/k8s"
	"poddy/internal/region"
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

// desktopWorkspaceInfo returns the template state of the workspace a desktop
// ticket belongs to. The VS Code extension polls it to surface a template
// update while the window is already open, without reopening the portal.
func (s *Server) desktopWorkspaceInfo(w http.ResponseWriter, r *http.Request) {
	if s.Regions == nil && s.Workspaces == nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	claims, err := s.verifyDesktopTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	type workspaceInfo struct {
		Name                    string `json:"name"`
		Phase                   string `json:"phase"`
		Template                string `json:"template,omitempty"`
		TemplateVersion         string `json:"templateVersion,omitempty"`
		TemplateActiveVersion   string `json:"templateActiveVersion,omitempty"`
		TemplateUpdateAvailable bool   `json:"templateUpdateAvailable"`
	}

	if s.Regions != nil {
		_, info, err := s.Regions.FindWorkspace(r.Context(), claims.Workspace, s.hubAdminIdentity())
		if err != nil {
			writeRegionError(w, err)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(claims.Owner), strings.TrimSpace(info.Owner)) {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, workspaceInfo{
			Name:                    claims.Workspace,
			Phase:                   info.Phase,
			Template:                info.Template,
			TemplateVersion:         info.TemplateVersion,
			TemplateActiveVersion:   info.TemplateActiveVersion,
			TemplateUpdateAvailable: info.TemplateUpdateAvailable,
		})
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
	writeJSON(w, http.StatusOK, workspaceInfo{
		Name:                    claims.Workspace,
		Phase:                   current.Phase,
		Template:                current.Template,
		TemplateVersion:         current.TemplateVersion,
		TemplateActiveVersion:   current.TemplateActiveVersion,
		TemplateUpdateAvailable: current.TemplateUpdateAvailable,
	})
}

// desktopStartWorkspace wakes a stopped workspace from the VS Code extension.
// It is idempotent: a workspace that is already running is returned unchanged.
func (s *Server) desktopStartWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.Regions == nil && s.Workspaces == nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	var req struct {
		Ticket string `json:"ticket"`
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
	setAuditDetail(r, "source", "vscode")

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
		if info.Phase == "Running" {
			writeJSON(w, http.StatusOK, info)
			return
		}
		client := s.Regions.Client(regionCfg.Name)
		if client == nil {
			regionUnavailable(w)
			return
		}
		var workspace k8s.Workspace
		err = client.DoJSON(r.Context(), http.MethodPost,
			"/api/workspaces/"+url.PathEscape(claims.Workspace)+"/start",
			s.hubAdminIdentity(),
			nil,
			&workspace,
		)
		if err != nil {
			var httpErr *region.HTTPError
			if errors.As(err, &httpErr) && httpErr.Status == http.StatusConflict {
				writeJSON(w, http.StatusOK, info)
				return
			}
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
	if current.Phase == "Running" {
		writeJSON(w, http.StatusOK, current)
		return
	}
	workspace, err := s.Workspaces.Start(r.Context(), claims.Workspace)
	if errors.Is(err, k8s.ErrAlreadyRunning) {
		workspace, err = s.Workspaces.GetWorkspace(r.Context(), claims.Workspace)
	}
	if apierrors.IsNotFound(err) {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	if err != nil {
		writeK8sError(w, err, http.StatusBadRequest)
		return
	}
	s.syncWorkspace(r.Context(), claims.Workspace)
	writeJSON(w, http.StatusOK, workspace)
}
