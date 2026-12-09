package server

import (
	"context"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"poddy/internal/auth"
	"poddy/internal/backup"
	"poddy/internal/clitoken"
	"poddy/internal/dotfiles"
	"poddy/internal/envstore"
	"poddy/internal/extension"
	"poddy/internal/externalauth"
	"poddy/internal/k8s"
	"poddy/internal/local"
	"poddy/internal/metadata"
	"poddy/internal/metrics"
	"poddy/internal/monitoring"
	"poddy/internal/quota"
	"poddy/internal/rbac"
	"poddy/internal/region"
	"poddy/internal/sshca"
	"poddy/internal/sshkeys"
	regiontunnel "poddy/internal/tunnel"
	"poddy/internal/userkeys"
	"poddy/internal/userstore"
)

const cookieName = "poddy_token"

type Server struct {
	Workspaces   *k8s.Manager
	WebFS        fs.FS
	Token        string
	TokenAdmin   bool
	Local        *local.Local
	Forwards     *Forwarder
	Regions      *region.Hub
	RegionTunnel *regiontunnel.RegionBroker
	RegionReady  func() bool
	RegionMode   bool
	RegionKey    string
	RegionName   string
	HubURL       string

	SSHHost           string
	SSHPort           string
	SSHKeyPath        string
	Windows           bool
	WindowsSSHKeyPath string
	SSHEnabled        bool
	SSHKeys           *sshkeys.Dynamic
	SSHAdminKeys      []string
	SSHAllowUnmapped  bool
	SSHCA             *sshca.CA
	SSHCertTTL        time.Duration
	UserKeys          *userkeys.Store
	DesktopSecret     []byte
	DesktopDial       func(ctx context.Context, workspace string, port int) (net.Conn, error)
	CLISecret         []byte
	CLITokens         clitoken.Store
	VSCodeExtension   extension.Metadata

	// OIDC is populated asynchronously after discovery succeeds so the portal
	// can start and answer health checks while the identity provider is down.
	OIDC            atomic.Pointer[auth.OIDC]
	OIDCConfigured  bool
	OIDCStatus      func() (bool, string)
	OIDCRedirectURL string

	RBAC        rbac.ConfigStore
	Users       userstore.Directory
	Shares      ShareStore
	Environment envstore.Store
	Dotfiles    dotfiles.Store
	Metadata    metadata.Store
	Access      k8s.AccessStore
	Quota       quota.Store
	Metrics     *metrics.Metrics
	Backups     *backup.Store

	LiveMetrics         *monitoring.Provider
	Prometheus          *monitoring.PrometheusClient
	Monitoring          MonitoringConfig
	WasteThresholds     monitoring.WasteThresholds
	WasteThresholdStore monitoring.WasteThresholdStore
	wasteThresholdsMu   sync.RWMutex
	DefaultIdleTimeout  time.Duration

	GlobalDotfiles dotfiles.Config

	ExternalAuth             *externalauth.Manager
	ExternalAuthURL          string
	ExternalAuthRedirectBase string
	AgentSigner              *regiontunnel.TokenSigner

	presenceMu          sync.Mutex
	presenceLast        map[string]time.Time
	cliLimitMu          sync.Mutex
	cliAuthorizeLimiter *rateLimiter
	cliTokenLimiter     *rateLimiter

	draining atomic.Bool
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("GET /terminal", s.terminalPage)
	mux.Handle("GET /static/", noCache(http.StripPrefix("/static/", http.FileServer(http.FS(s.WebFS)))))
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /oidc/login", s.oidcLogin)
	mux.HandleFunc("GET /oidc/callback", s.oidcCallback)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/me/quota", s.myQuota)
	mux.HandleFunc("GET /api/access/requests", s.accessRequests)
	mux.HandleFunc("GET /api/me/ssh-keys", s.listSSHKeys)
	mux.HandleFunc("POST /api/me/ssh-keys", s.addSSHKey)
	mux.HandleFunc("DELETE /api/me/ssh-keys/{id}", s.removeSSHKey)
	mux.HandleFunc("GET /api/me/dotfiles", s.myDotfiles)
	mux.HandleFunc("PUT /api/me/dotfiles", s.setMyDotfiles)
	mux.HandleFunc("DELETE /api/me/dotfiles", s.deleteMyDotfiles)
	mux.HandleFunc("POST /api/me/ssh-certificate", s.issueSSHCertificate)
	mux.HandleFunc("GET /api/cli/authorize", s.cliAuthorize)
	mux.HandleFunc("POST /api/cli/token", s.cliToken)
	mux.HandleFunc("POST /api/cli/logout", s.cliLogout)
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("GET /api/monitoring/overview", s.monitoringOverview)
	mux.HandleFunc("GET /api/monitoring/history", s.monitoringHistory)
	mux.HandleFunc("GET /api/monitoring/finops", s.finOps)
	mux.HandleFunc("GET /api/monitoring/waste-thresholds", s.wasteThresholdsConfig)
	mux.HandleFunc("PUT /api/monitoring/waste-thresholds", s.updateWasteThresholdsConfig)
	mux.HandleFunc("GET /api/audit", s.auditLog)
	mux.HandleFunc("GET /api/regions", s.regionSummaries)
	mux.HandleFunc("GET /api/templates", s.templates)
	mux.HandleFunc("GET /api/templates/{name}/versions", s.templateVersions)
	mux.HandleFunc("GET /api/templates/{name}/access", s.templateAccess)
	mux.HandleFunc("PUT /api/templates/{name}/access", s.updateTemplateAccess)
	mux.HandleFunc("GET /api/external-auth", s.externalAuthStatus)
	mux.HandleFunc("POST /api/external-auth/{id}/disconnect", s.externalAuthDisconnect)
	mux.HandleFunc("GET /external-auth/{id}/login", s.externalAuthLogin)
	mux.HandleFunc("GET /external-auth/{id}/cli", s.externalAuthCLI)
	mux.HandleFunc("GET /external-auth/{id}/callback", s.externalAuthCallback)
	mux.HandleFunc("POST /api/workspaces/{name}/external-auth/{id}/login", s.workspaceExternalAuthLogin)
	mux.HandleFunc("GET /api/workspaces/{name}/external-auth/env", s.workspaceExternalAuthEnv)
	mux.HandleFunc("GET /api/workspaces/{name}/external-auth/{id}/token", s.workspaceExternalAuthToken)
	mux.HandleFunc("GET /api/workspaces/{name}/git-askpass", s.workspaceGitAskpass)
	mux.HandleFunc("PUT /api/internal/ssh-keys/{owner}", s.regionReplaceSSHKeys)
	mux.HandleFunc("PUT /api/internal/region/workspaces/{name}/ssh-keys", s.regionSyncWorkspaceSSHKeys)
	mux.HandleFunc("GET /api/internal/region/tunnel", s.regionTunnel)
	mux.HandleFunc("POST /api/internal/region/dotfiles", s.regionDotfiles)
	mux.HandleFunc("POST /api/internal/region/external-auth", s.regionExternalAuth)
	mux.HandleFunc("GET /api/internal/region/access", s.regionAccessState)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/request", s.regionAccessRequest)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/approve", s.regionAccessApprove)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/deny", s.regionAccessDeny)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/revoke", s.regionAccessRevoke)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/share", s.regionAccessShare)
	mux.HandleFunc("POST /api/internal/region/access/{workspace}/unshare", s.regionAccessUnshare)
	mux.HandleFunc("PUT /api/internal/region/access/{workspace}/presence/{session}", s.regionAccessPresence)
	mux.HandleFunc("DELETE /api/internal/region/access/{workspace}/presence/{session}", s.regionAccessClearPresence)
	mux.HandleFunc("DELETE /api/internal/region/access/{workspace}", s.regionAccessDeleteWorkspace)
	mux.HandleFunc("GET /api/internal/region/quotas/users", s.regionUserQuotas)
	mux.HandleFunc("PUT /api/internal/region/quotas/users/{identity}", s.regionSetUserQuota)
	mux.HandleFunc("DELETE /api/internal/region/quotas/users/{identity}", s.regionDeleteUserQuota)
	mux.HandleFunc("GET /api/internal/region/quotas/teams", s.regionTeamQuotas)
	mux.HandleFunc("PUT /api/internal/region/quotas/teams/{team}", s.regionSetTeamQuota)
	mux.HandleFunc("DELETE /api/internal/region/quotas/teams/{team}", s.regionDeleteTeamQuota)
	mux.HandleFunc("GET /api/users", s.users)
	mux.HandleFunc("GET /api/environment", s.listEnvironment)
	mux.HandleFunc("PUT /api/environment", s.setEnvironment)
	mux.HandleFunc("DELETE /api/environment", s.deleteEnvironment)
	mux.HandleFunc("POST /api/internal/region/environment", s.regionEnvironment)
	mux.HandleFunc("DELETE /api/internal/region/environment", s.deleteRegionEnvironment)
	mux.HandleFunc("GET /api/user-quotas", s.userQuotas)
	mux.HandleFunc("GET /api/user-quotas/{identity}", s.userQuotaDetails)
	mux.HandleFunc("PUT /api/user-quotas/{identity}", s.updateUserQuota)
	mux.HandleFunc("DELETE /api/user-quotas/{identity}", s.deleteUserQuota)
	mux.HandleFunc("GET /api/teams", s.teams)
	mux.HandleFunc("GET /api/teams/{name}", s.team)
	mux.HandleFunc("PUT /api/teams/{name}", s.updateTeam)
	mux.HandleFunc("DELETE /api/teams/{name}", s.deleteTeam)
	mux.HandleFunc("GET /api/volumes", s.volumes)
	mux.HandleFunc("DELETE /api/volumes/{name}", s.deleteVolume)
	mux.HandleFunc("GET /api/volumes/{name}/backups", s.volumeBackups)
	mux.HandleFunc("POST /api/volumes/{name}/backups", s.createVolumeBackup)
	mux.HandleFunc("DELETE /api/volumes/{name}/backups", s.deleteVolumeBackup)
	mux.HandleFunc("POST /api/volumes/{name}/restore", s.restoreVolume)
	mux.HandleFunc("POST /api/volumes/{name}/restore-from", s.restoreVolumeFrom)
	mux.HandleFunc("GET /api/workspaces", s.list)
	mux.HandleFunc("GET /api/topology", s.topology)
	mux.HandleFunc("GET /api/workspaces/{name}", s.workspaceDetails)
	mux.HandleFunc("GET /api/workspaces/{name}/metrics", s.workspaceMetrics)
	mux.HandleFunc("GET /api/workspaces/{name}/metrics/history", s.workspaceMetricsHistory)
	mux.HandleFunc("GET /api/workspaces/{name}/monitoring/egress", s.workspaceEgress)
	mux.HandleFunc("GET /api/workspaces/{name}/edge", s.workspaceEdge)
	mux.HandleFunc("GET /api/workspaces/{name}/ports", s.workspacePorts)
	mux.HandleFunc("PUT /api/workspaces/{name}/ports/{port}/share", s.workspaceShare)
	mux.HandleFunc("/api/workspaces/{name}/ports/{port}", s.workspacePortRedirect)
	mux.HandleFunc("/api/workspaces/{name}/ports/{port}/", s.workspacePortProxy)
	mux.HandleFunc("GET /api/workspaces/{name}/logs", s.workspaceLogs)
	mux.HandleFunc("GET /api/workspaces/{name}/access", s.workspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/request", s.requestWorkspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/approve", s.approveWorkspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/deny", s.denyWorkspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/revoke", s.revokeWorkspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/share", s.shareWorkspaceAccess)
	mux.HandleFunc("POST /api/workspaces/{name}/access/unshare", s.unshareWorkspaceAccess)
	mux.HandleFunc("GET /api/workspaces/{name}/manifests", s.workspaceManifests)
	mux.HandleFunc("POST /api/workspaces", s.create)
	mux.HandleFunc("DELETE /api/workspaces/{name}", s.remove)
	mux.HandleFunc("POST /api/workspaces/{name}/stop", s.stop)
	mux.HandleFunc("POST /api/workspaces/{name}/start", s.start)
	mux.HandleFunc("POST /api/workspaces/{name}/restart", s.restart)
	mux.HandleFunc("PUT /api/workspaces/{name}/template", s.updateWorkspaceTemplate)
	mux.HandleFunc("PUT /api/workspaces/{name}/parameters", s.updateWorkspaceParameters)
	mux.HandleFunc("PUT /api/workspaces/{name}/schedule", s.updateWorkspaceSchedule)
	mux.HandleFunc("PUT /api/workspaces/{name}/idle", s.updateWorkspaceIdle)
	mux.HandleFunc("POST /api/workspaces/{name}/vscode", s.vscode)
	mux.HandleFunc("POST /api/workspaces/{name}/cursor", s.cursor)
	mux.HandleFunc("POST /api/workspaces/{name}/gateway", s.gateway)
	mux.HandleFunc("POST /api/workspaces/{name}/desktop", s.desktop)
	mux.HandleFunc("POST /api/desktop/enroll", s.desktopEnroll)
	mux.HandleFunc("POST /api/desktop/workspace/start", s.desktopStartWorkspace)
	mux.HandleFunc("POST /api/desktop/workspace/update", s.desktopUpdateWorkspace)
	mux.HandleFunc("GET /api/desktop/ssh", s.desktopSSH)
	mux.HandleFunc("GET /api/desktop/workspace", s.desktopWorkspaceInfo)
	mux.HandleFunc("/api/workspaces/{name}/code/", s.browserVSCode)
	mux.HandleFunc("/api/workspaces/{name}/lab", s.browserJupyterRedirect)
	mux.HandleFunc("/api/workspaces/{name}/lab/", s.browserJupyter)
	mux.HandleFunc("GET /share/{token}", s.shareLink)
	mux.HandleFunc("GET /share/{region}/{token}", s.regionShareLink)
	mux.HandleFunc("GET /ws", s.terminal)
	return s.drainMiddleware(s.metricsMiddleware(s.auth(s.audit(mux))))
}

func (s *Server) StartDraining() {
	s.draining.Store(true)
}

func (s *Server) Draining() bool {
	return s.draining.Load()
}

func (s *Server) drainMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || !s.Draining() {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Connection", "close")
		w.Header().Set("Retry-After", "1")
		http.Error(w, "draining", http.StatusServiceUnavailable)
	})
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, "index.html")
}

func (s *Server) terminalPage(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, "terminal.html")
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if s.Draining() {
		http.Error(w, "draining", http.StatusServiceUnavailable)
		return
	}
	if s.RegionMode && s.RegionReady != nil && !s.RegionReady() {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "region tunnel is not connected", http.StatusServiceUnavailable)
		return
	}
	if s.OIDCStatus != nil {
		if ready, reason := s.OIDCStatus(); !ready {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "OIDC discovery is not ready: "+reason, http.StatusServiceUnavailable)
			return
		}
	}
	if s.Workspaces != nil && s.Workspaces.Templates != nil && s.Workspaces.DefaultTemplate != "" {
		if _, err := s.Workspaces.Templates.Get(s.Workspaces.DefaultTemplate); err != nil {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "default workspace template is not loaded: "+err.Error()+"; install poddy-templates in the workspace namespace", http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	regions := []map[string]any{}
	if s.Regions != nil {
		for _, cfg := range s.Regions.Configs() {
			regions = append(regions, regionConfigInfo(cfg, s.SSHHost, s.SSHPort))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ssh":               s.SSHEnabled,
		"sshCertificates":   s.SSHEnabled && s.SSHCA != nil,
		"sshHost":           s.SSHHost,
		"sshPort":           s.SSHPort,
		"sshKeyPath":        s.SSHKeyPath,
		"windows":           s.Windows,
		"windowsSSHKeyPath": s.WindowsSSHKeyPath,
		"localMode":         s.Local != nil,
		"localVSCode":       s.Local != nil && s.Local.HasVSCode(),
		"localCursor":       s.Local != nil && s.Local.HasCursor(),
		"vscodeExtension":   s.VSCodeExtension,
		"regionMode":        s.RegionMode,
		"regionName":        s.RegionName,
		"regions":           regions,
		"monitoring": map[string]any{
			"enabled":       s.Monitoring.Enabled,
			"live":          s.Monitoring.Live,
			"history":       s.Monitoring.History && s.Prometheus != nil,
			"egress":        s.Monitoring.Egress && s.Prometheus != nil,
			"global":        s.Monitoring.Global,
			"costs":         s.Monitoring.Costs,
			"costsForUsers": s.Monitoring.CostsForUsers,
			"pricing":       s.Monitoring.Pricing,
		},
	})
}

func (s *Server) serveFile(w http.ResponseWriter, name string) {
	data, err := fs.ReadFile(s.WebFS, name)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}
