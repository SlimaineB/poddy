package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"poddy/internal/region"
	"poddy/internal/userkeys"
)

const (
	desktopTicketTTL      = 12 * time.Hour
	desktopExtensionID    = "slimaineb.poddy-remote"
	desktopTicketAudience = "poddy-vscode-desktop"
)

type desktopClaims struct {
	Owner     string `json:"owner"`
	Workspace string `json:"workspace"`
	User      string `json:"user,omitempty"`
	Audience  string `json:"aud"`
	Expires   int64  `json:"exp"`
}

type desktopPayload struct {
	API                     string `json:"api"`
	ConnectAPI              string `json:"connectApi,omitempty"`
	ConnectTicket           string `json:"connectTicket,omitempty"`
	Transport               string `json:"transport,omitempty"`
	Workspace               string `json:"workspace"`
	WorkspacePath           string `json:"workspacePath,omitempty"`
	WorkspacePhase          string `json:"workspacePhase,omitempty"`
	Template                string `json:"template,omitempty"`
	TemplateVersion         string `json:"templateVersion,omitempty"`
	TemplateActiveVersion   string `json:"templateActiveVersion,omitempty"`
	TemplateUpdateAvailable bool   `json:"templateUpdateAvailable,omitempty"`
	User                    string `json:"user"`
	SSHHost                 string `json:"sshHost"`
	SSHPort                 string `json:"sshPort"`
	Ticket                  string `json:"ticket"`
}

func (s *Server) desktop(w http.ResponseWriter, r *http.Request) {
	scheme := "vscode"
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("editor"))) {
	case "", "vscode":
	case "cursor":
		scheme = "cursor"
	default:
		http.Error(w, "unsupported editor", http.StatusBadRequest)
		return
	}

	name := r.PathValue("name")
	id, ok := s.currentIdentity(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	cfg, err := s.loadRBAC(r)
	if err != nil {
		http.Error(w, "rbac: "+err.Error(), http.StatusInternalServerError)
		return
	}
	sshHost := s.SSHHost
	sshPort := s.SSHPort
	owner := ""
	admin := s.isAdmin(id, cfg)
	workspacePhase := ""
	workspacePath := ""
	workspaceUser := ""
	templateName := ""
	templateVersion := ""
	templateActiveVersion := ""
	templateUpdateAvailable := false
	var regionCfg region.Config
	if s.Regions != nil {
		var info region.WorkspaceInfo
		var findErr error
		regionCfg, info, findErr = s.Regions.FindWorkspace(r.Context(), name, s.hubIdentity(id, admin))
		if findErr != nil {
			writeRegionError(w, findErr)
			return
		}
		owner = info.Owner
		workspacePhase = info.Phase
		workspacePath = info.WorkspacePath
		if strings.TrimSpace(info.WorkspaceUser) != "" {
			workspaceUser = info.WorkspaceUser
		}
		templateName = info.Template
		templateVersion = info.TemplateVersion
		templateActiveVersion = info.TemplateActiveVersion
		templateUpdateAvailable = info.TemplateUpdateAvailable
		if owner != "" && !strings.EqualFold(owner, ownerID(id.User)) {
			if !admin {
				http.Error(w, "workspace not found", http.StatusNotFound)
				return
			}
			if info.Access != nil && !info.Access.Allowed {
				s.denyInteractive(w, id, cfg)
				return
			}
		}
	} else {
		if s.Workspaces == nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		decision, err := s.interactiveAccess(r, name, id, cfg)
		if err != nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		if !decision.Allowed {
			s.denyInteractive(w, id, cfg)
			return
		}
		owner = decision.Owner
		if workspace, err := s.Workspaces.GetWorkspace(r.Context(), name); err == nil {
			workspacePhase = workspace.Phase
			workspacePath = workspace.WorkspacePath
			if strings.TrimSpace(workspace.WorkspaceUser) != "" {
				workspaceUser = workspace.WorkspaceUser
			}
			templateName = workspace.Template
			templateVersion = workspace.TemplateVersion
			templateActiveVersion = workspace.TemplateActiveVersion
			templateUpdateAvailable = workspace.TemplateUpdateAvailable
		}
	}
	if strings.TrimSpace(workspaceUser) == "" {
		workspaceUser = s.workspaceUser(r.Context(), name)
	}
	s.syncOwnerSSHKeys(r.Context(), owner)
	s.syncWorkspaceSSHKeys(r.Context(), name)
	log.Printf("desktop issue workspace=%s owner=%s user=%s admin=%v", name, owner, ownerID(id.User), admin)
	if sshHost == "" {
		http.Error(w, "SSH is not configured", http.StatusNotImplemented)
		return
	}

	ticket, err := s.signDesktopTicket(desktopClaims{
		Owner:     owner,
		Workspace: name,
		User:      workspaceUser,
		Audience:  desktopTicketAudience,
		Expires:   time.Now().Add(desktopTicketTTL).Unix(),
	})
	if err != nil {
		http.Error(w, "cannot create ticket", http.StatusInternalServerError)
		return
	}
	transport := "direct"
	if s.DesktopDial != nil {
		transport = "portal"
	}
	connectAPI := ""
	connectTicket := ""
	if regionCfg.EdgeURL != "" && transport == "portal" {
		connectAPI = regionCfg.EdgeURL
		connectTicket, err = region.SignEdgeTicket(regionCfg.Key, region.EdgeClaims{
			Region:    regionCfg.Name,
			Workspace: name,
			Route:     region.EdgeRouteDesktop,
			User:      ownerID(id.User),
			Expires:   edgeTicketExpiry(region.EdgeRouteDesktop).Unix(),
		})
		if err != nil {
			http.Error(w, "cannot create edge ticket", http.StatusInternalServerError)
			return
		}
	}
	payload, err := json.Marshal(desktopPayload{
		API:                     requestBaseURL(r),
		ConnectAPI:              connectAPI,
		ConnectTicket:           connectTicket,
		Transport:               transport,
		Workspace:               name,
		WorkspacePath:           workspacePath,
		WorkspacePhase:          workspacePhase,
		Template:                templateName,
		TemplateVersion:         templateVersion,
		TemplateActiveVersion:   templateActiveVersion,
		TemplateUpdateAvailable: templateUpdateAvailable,
		User:                    workspaceUser,
		SSHHost:                 sshHost,
		SSHPort:                 sshPort,
		Ticket:                  ticket,
	})
	if err != nil {
		http.Error(w, "cannot create ticket", http.StatusInternalServerError)
		return
	}
	url := fmt.Sprintf("%s://%s/connect?payload=%s", scheme, desktopExtensionID, base64.RawURLEncoding.EncodeToString(payload))
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

func (s *Server) desktopEnroll(w http.ResponseWriter, r *http.Request) {
	if s.UserKeys == nil || s.SSHKeys == nil {
		http.Error(w, "SSH keys are not enabled", http.StatusNotFound)
		return
	}
	var req struct {
		Ticket    string `json:"ticket"`
		PublicKey string `json:"publicKey"`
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
	if strings.TrimSpace(req.PublicKey) == "" {
		http.Error(w, "public key is required", http.StatusBadRequest)
		return
	}

	if s.Regions != nil {
		_, info, err := s.Regions.FindWorkspace(r.Context(), claims.Workspace, s.hubAdminIdentity())
		if err != nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(claims.Owner), strings.TrimSpace(info.Owner)) {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
	} else if s.Workspaces != nil {
		workspace, err := s.Workspaces.GetWorkspace(r.Context(), claims.Workspace)
		if err != nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(claims.Owner), strings.TrimSpace(workspace.Owner)) {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
	}

	key, err := s.UserKeys.Add(r.Context(), claims.Owner, req.PublicKey)
	duplicate := errors.Is(err, userkeys.ErrDuplicate)
	switch {
	case duplicate:
		// Reconnecting with the same machine key is the normal case, but the
		// key still has to be present in every workspace of this owner, including
		// workspaces created after the first enrollment.
	case errors.Is(err, userkeys.ErrLimit):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.reloadSSHKeys(r.Context()); err != nil {
		log.Printf("desktop: reload ssh keys: %v", err)
	}
	s.syncOwnerSSHKeys(r.Context(), claims.Owner)
	s.syncWorkspaceSSHKeys(r.Context(), claims.Workspace)
	resp := map[string]any{"id": key.ID, "fingerprint": key.Fingerprint}
	if !duplicate {
		resp["added"] = true
	}
	log.Printf("desktop enroll debug workspace=%s sshCA=%v publicKeyPrefix=%q", claims.Workspace, s.SSHCA != nil, strings.TrimSpace(req.PublicKey)[:min(40, len(strings.TrimSpace(req.PublicKey)))])
	if s.SSHCA != nil {
		pub, _, _, _, parseErr := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(req.PublicKey)))
		log.Printf("desktop enroll debug parse workspace=%s err=%v pub=%v", claims.Workspace, parseErr, pub != nil)
		if parseErr == nil {
			ttl := s.SSHCertTTL
			if ttl <= 0 {
				ttl = desktopTicketTTL
			}
			principal := strings.TrimSpace(claims.User)
			if principal == "" {
				principal = s.workspaceUser(r.Context(), claims.Workspace)
			}
			cert, signErr := s.SSHCA.Sign(pub, principal, claims.Owner, claims.Workspace, false, ttl)
			log.Printf("desktop enroll debug sign workspace=%s err=%v cert=%v", claims.Workspace, signErr, cert != nil)
			if signErr == nil {
				resp["certificate"] = string(ssh.MarshalAuthorizedKey(cert))
			}
		}
	}
	log.Printf("desktop enroll workspace=%s owner=%s duplicate=%v hasCert=%v", claims.Workspace, claims.Owner, duplicate, resp["certificate"] != nil)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) syncOwnerSSHKeys(ctx context.Context, owner string) {
	if strings.TrimSpace(owner) == "" {
		return
	}
	if s.Workspaces != nil {
		if err := s.Workspaces.SyncSSHKeysForOwner(ctx, owner); err != nil {
			log.Printf("desktop: sync workspaces: %v", err)
		}
	}
	s.hubSyncSSHKeys(ctx, owner)
}

func (s *Server) signDesktopTicket(claims desktopClaims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.desktopMAC(body)), nil
}

func (s *Server) verifyDesktopTicket(ticket string) (desktopClaims, error) {
	var claims desktopClaims
	parts := strings.Split(ticket, ".")
	if len(parts) != 2 {
		return claims, errors.New("invalid ticket")
	}
	body := parts[0]
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(got) == 0 {
		return claims, errors.New("invalid ticket")
	}
	if !hmac.Equal(got, s.desktopMAC(body)) {
		return claims, errors.New("invalid ticket")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return claims, errors.New("invalid ticket")
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return claims, errors.New("invalid ticket")
	}
	if claims.Audience != desktopTicketAudience || claims.Owner == "" || claims.Workspace == "" {
		return claims, errors.New("invalid ticket")
	}
	if time.Now().After(time.Unix(claims.Expires, 0)) {
		return claims, errors.New("ticket expired")
	}
	return claims, nil
}

func (s *Server) desktopMAC(body string) []byte {
	mac := hmac.New(sha256.New, s.DesktopSecret)
	_, _ = mac.Write([]byte(body))
	return mac.Sum(nil)
}
