package region

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"time"

	"poddy/internal/dotfiles"
	"poddy/internal/k8s"
	"poddy/internal/monitoring"
	"poddy/internal/templates"
)

type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("region returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("region returned HTTP %d: %s", e.Status, e.Message)
}

type TunnelDialer interface {
	Dial(ctx context.Context, region, target string) (net.Conn, error)
	Connected(region string) bool
}

type Client struct {
	cfg    Config
	http   *http.Client
	tunnel TunnelDialer
}

type WorkspaceInfo struct {
	Name                    string               `json:"name"`
	Template                string               `json:"template"`
	TemplateVersion         string               `json:"templateVersion,omitempty"`
	TemplateActiveVersion   string               `json:"templateActiveVersion,omitempty"`
	TemplateUpdateAvailable bool                 `json:"templateUpdateAvailable,omitempty"`
	Phase                   string               `json:"phase"`
	Image                   string               `json:"image"`
	Owner                   string               `json:"owner"`
	WorkspacePath           string               `json:"workspacePath,omitempty"`
	WorkspaceUser           string               `json:"workspaceUser,omitempty"`
	Persistent              bool                 `json:"persistent"`
	BrowserVSCode           bool                 `json:"browserVSCode"`
	JupyterLab              bool                 `json:"jupyterLab"`
	Apps                    []string             `json:"apps"`
	CreatedAt               time.Time            `json:"createdAt"`
	Access                  *k8s.WorkspaceAccess `json:"access,omitempty"`
}

type TopologyResource struct {
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Phase        string   `json:"phase,omitempty"`
	StorageClass string   `json:"storageClass,omitempty"`
	Capacity     string   `json:"capacity,omitempty"`
	Requested    string   `json:"requested,omitempty"`
	AccessModes  []string `json:"accessModes,omitempty"`
	VolumeName   string   `json:"volumeName,omitempty"`
}

type TopologyWorkspace struct {
	Name          string                `json:"name"`
	Template      string                `json:"template,omitempty"`
	Phase         string                `json:"phase,omitempty"`
	Image         string                `json:"image,omitempty"`
	Persistent    bool                  `json:"persistent"`
	BrowserVSCode bool                  `json:"browserVSCode,omitempty"`
	JupyterLab    bool                  `json:"jupyterLab,omitempty"`
	CreatedAt     string                `json:"createdAt,omitempty"`
	Region        string                `json:"region,omitempty"`
	Resources     []TopologyResource    `json:"resources"`
	Presence      []k8s.PresenceSummary `json:"presence,omitempty"`
}

type TopologyUser struct {
	Identity       string              `json:"identity"`
	Name           string              `json:"name"`
	Current        bool                `json:"current"`
	WorkspaceCount int                 `json:"workspaceCount"`
	VolumeCount    int                 `json:"volumeCount"`
	StorageBytes   int64               `json:"storageBytes"`
	Workspaces     []TopologyWorkspace `json:"workspaces"`
}

type TopologyTotals struct {
	Users        int   `json:"users"`
	Workspaces   int   `json:"workspaces"`
	Volumes      int   `json:"volumes"`
	StorageBytes int64 `json:"storageBytes"`
}

type Topology struct {
	Totals  TopologyTotals `json:"totals"`
	Users   []TopologyUser `json:"users"`
	Total   int            `json:"total,omitempty"`
	Page    int            `json:"page,omitempty"`
	PerPage int            `json:"perPage,omitempty"`
	Pages   int            `json:"pages,omitempty"`
}

func NewClient(cfg Config) *Client {
	c := &Client{cfg: cfg}
	transport := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if c.tunnelConnected() {
				return nil, nil
			}
			return http.ProxyFromEnvironment(req)
		},
		DialContext:           c.dialContext,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
	}
	c.http = &http.Client{Transport: transport}
	return c
}

func (c *Client) Config() Config { return c.cfg }

func (c *Client) SetTunnel(d TunnelDialer) { c.tunnel = d }

// DialTunnel opens a raw stream through the region tunnel. The hub's
// PeerRegionDialer makes this work from any portal replica, including replicas
// that do not own the region's tunnel connection.
func (c *Client) DialTunnel(ctx context.Context, target string) (net.Conn, error) {
	if c == nil || c.tunnel == nil || !c.tunnelConnected() {
		name := ""
		if c != nil {
			name = c.cfg.Name
		}
		return nil, fmt.Errorf("region %q tunnel is not connected", name)
	}
	return c.tunnel.Dial(ctx, c.cfg.Name, target)
}

func (c *Client) tunnelConnected() bool {
	return c.tunnel != nil && c.tunnel.Connected(c.cfg.Name)
}

func (c *Client) baseURL() string {
	if strings.TrimSpace(c.cfg.URL) != "" {
		return c.cfg.URL
	}
	return "http://region.invalid"
}

func (c *Client) available() bool {
	return strings.TrimSpace(c.cfg.URL) != "" || c.tunnelConnected()
}

func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if c.tunnelConnected() {
		return c.tunnel.Dial(ctx, c.cfg.Name, "region-http")
	}
	if strings.TrimSpace(c.cfg.URL) == "" {
		return nil, fmt.Errorf("region %s tunnel is not connected", c.cfg.Name)
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, addr)
}

func (c *Client) List(ctx context.Context, identity Identity) ([]k8s.Workspace, error) {
	var out []k8s.Workspace
	if err := c.doJSON(ctx, http.MethodGet, "/api/workspaces", identity, nil, &out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Region = c.cfg.Name
	}
	return out, nil
}

func (c *Client) GetWorkspace(ctx context.Context, name string, identity Identity) (WorkspaceInfo, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/workspaces/"+url.PathEscape(name), identity, nil, &out); err != nil {
		return WorkspaceInfo{}, err
	}
	return infoFromMap(out), nil
}

func (c *Client) Details(ctx context.Context, name string, identity Identity) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/workspaces/"+url.PathEscape(name), identity, nil, &out); err != nil {
		return nil, err
	}
	out["region"] = c.cfg.Name
	out["regionDisplayName"] = c.cfg.DisplayName
	return out, nil
}

func (c *Client) MonitoringOverview(ctx context.Context, identity Identity) (monitoring.Overview, error) {
	var out monitoring.Overview
	if err := c.doJSON(ctx, http.MethodGet, "/api/monitoring/overview", identity, nil, &out); err != nil {
		return monitoring.Overview{}, err
	}
	for i := range out.Workspaces {
		if out.Workspaces[i].Region == "" {
			out.Workspaces[i].Region = c.cfg.Name
		}
	}
	return out, nil
}

func (c *Client) MonitoringHistory(ctx context.Context, rangeValue, stepValue string, identity Identity) (monitoring.History, error) {
	values := url.Values{}
	if rangeValue != "" {
		values.Set("range", rangeValue)
	}
	if stepValue != "" {
		values.Set("step", stepValue)
	}
	path := "/api/monitoring/history"
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out monitoring.History
	if err := c.doJSON(ctx, http.MethodGet, path, identity, nil, &out); err != nil {
		return monitoring.History{}, err
	}
	return out, nil
}

func (c *Client) Create(ctx context.Context, req k8s.CreateRequest, identity Identity) (k8s.Workspace, error) {
	var out k8s.Workspace
	if err := c.doJSON(ctx, http.MethodPost, "/api/workspaces", identity, req, &out); err != nil {
		return k8s.Workspace{}, err
	}
	out.Region = c.cfg.Name
	return out, nil
}

type VolumesResponse struct {
	Volumes []k8s.Volume
	Backup  bool
}

func (c *Client) VolumesResponse(ctx context.Context, identity Identity) (VolumesResponse, error) {
	var response struct {
		Volumes []k8s.Volume `json:"volumes"`
		Backup  bool         `json:"backup"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/volumes", identity, nil, &response); err != nil {
		return VolumesResponse{}, err
	}
	for i := range response.Volumes {
		response.Volumes[i].Region = c.cfg.Name
	}
	return VolumesResponse{Volumes: response.Volumes, Backup: response.Backup}, nil
}

func (c *Client) Volumes(ctx context.Context, identity Identity) ([]k8s.Volume, error) {
	response, err := c.VolumesResponse(ctx, identity)
	if err != nil {
		return nil, err
	}
	return response.Volumes, nil
}

func (c *Client) RestoreFrom(ctx context.Context, target, source, key string, clean bool, identity Identity) error {
	body := struct {
		Source string `json:"source"`
		Key    string `json:"key"`
		Clean  bool   `json:"clean"`
	}{Source: source, Key: key, Clean: clean}
	return c.doJSON(ctx, http.MethodPost, "/api/volumes/"+url.PathEscape(target)+"/restore-from", identity, body, nil)
}

func (c *Client) Topology(ctx context.Context, identity Identity) (Topology, error) {
	var out Topology
	if err := c.doJSON(ctx, http.MethodGet, "/api/topology", identity, nil, &out); err != nil {
		return Topology{}, err
	}
	for i := range out.Users {
		for j := range out.Users[i].Workspaces {
			out.Users[i].Workspaces[j].Region = c.cfg.Name
		}
	}
	return out, nil
}

type ExternalAuthRequest struct {
	Owner        string                   `json:"owner"`
	Workspace    string                   `json:"workspace"`
	PortalURL    string                   `json:"portalUrl,omitempty"`
	Requirements []templates.ExternalAuth `json:"requirements"`
}

type ExternalAuthResponse struct {
	Env   map[string]string `json:"env"`
	Token string            `json:"token,omitempty"`
}

func (c *Client) FetchExternalAuth(ctx context.Context, req ExternalAuthRequest, identity Identity) (ExternalAuthResponse, error) {
	var out ExternalAuthResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/internal/region/external-auth", identity, req, &out)
	return out, err
}

type EnvironmentRequest struct {
	Owner     string `json:"owner"`
	Template  string `json:"template"`
	Workspace string `json:"workspace"`
}

type EnvironmentResponse struct {
	Values  map[string]string `json:"values"`
	Secrets []string          `json:"secrets"`
}

func (c *Client) FetchEnvironment(ctx context.Context, req EnvironmentRequest, identity Identity) (EnvironmentResponse, error) {
	var out EnvironmentResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/internal/region/environment", identity, req, &out)
	return out, err
}

type DotfilesRequest struct {
	Owner string `json:"owner"`
}

func (c *Client) FetchDotfiles(ctx context.Context, req DotfilesRequest, identity Identity) (dotfiles.Config, error) {
	var out struct {
		URL    string `json:"url"`
		Branch string `json:"branch"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/internal/region/dotfiles", identity, req, &out); err != nil {
		return dotfiles.Config{}, err
	}
	return dotfiles.Config{URL: out.URL, Branch: out.Branch}, nil
}

// DeleteEnvironment removes the environment rows for a workspace. Region
// managers call this after deleting a workspace so no stale secret values are
// applied if the same name is created again.
func (c *Client) DeleteEnvironment(ctx context.Context, workspace string, identity Identity) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/internal/region/environment?target="+url.QueryEscape(workspace), identity, nil, nil)
}

func (c *Client) ReplaceSSHKeys(ctx context.Context, owner string, keys []string, identity Identity) error {
	body := struct {
		Keys []string `json:"keys"`
	}{Keys: keys}
	return c.doJSON(ctx, http.MethodPut, "/api/internal/ssh-keys/"+url.PathEscape(owner), identity, body, nil)
}

func (c *Client) SyncWorkspaceSSHKeys(ctx context.Context, workspace string, identity Identity) error {
	return c.doJSON(ctx, http.MethodPut, "/api/internal/region/workspaces/"+url.PathEscape(workspace)+"/ssh-keys", identity, nil, nil)
}

// DoJSON calls an internal hub endpoint with the region identity. It is used by
// region components that must read shared state from the control plane instead
// of connecting to its database.
func (c *Client) DoJSON(ctx context.Context, method, path string, identity Identity, body, out any) error {
	return c.doJSON(ctx, method, path, identity, body, out)
}

func (c *Client) doJSON(ctx context.Context, method, path string, identity Identity, body, out any) error {
	if !c.available() {
		return fmt.Errorf("region %s is not connected", c.cfg.Name)
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, reader)
	if err != nil {
		return err
	}
	token, err := SignIdentity(c.cfg.Key, identity)
	if err != nil {
		return err
	}
	req.Header.Set(IdentityHeader, token)
	req.Header.Set(RegionNameHeader, c.cfg.Name)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			return nil
		}
		return json.NewDecoder(resp.Body).Decode(out)
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return &HTTPError{Status: resp.StatusCode, Message: strings.TrimSpace(string(message))}
}

func regionUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	http.Error(w, "region unavailable", http.StatusServiceUnavailable)
}

func (c *Client) Proxy(w http.ResponseWriter, r *http.Request, identity Identity) {
	c.proxy(w, r, &identity)
}

func (c *Client) ProxyAnonymous(w http.ResponseWriter, r *http.Request) {
	c.proxy(w, r, nil)
}

func (c *Client) proxy(w http.ResponseWriter, r *http.Request, identity *Identity) {
	if !c.available() {
		regionUnavailable(w)
		return
	}
	target, err := url.Parse(c.baseURL())
	if err != nil {
		http.Error(w, "invalid region URL", http.StatusBadGateway)
		return
	}
	token := ""
	if identity != nil {
		token, err = SignIdentity(c.cfg.Key, *identity)
		if err != nil {
			http.Error(w, "cannot sign region identity", http.StatusInternalServerError)
			return
		}
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = c.http.Transport
	proxy.FlushInterval = 100 * time.Millisecond
	originalHost := r.Host
	originalProto := "http"
	if r.TLS != nil {
		originalProto = "https"
	}
	if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
		originalProto = strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Header.Del(IdentityHeader)
		req.Header.Del("Authorization")
		if identity != nil {
			req.Header.Set(IdentityHeader, token)
		}
		req.Header.Set("X-Forwarded-Host", originalHost)
		req.Header.Set("X-Forwarded-Proto", originalProto)
		req.Host = originalHost
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("region %s proxy %s: %v", strings.ReplaceAll(strings.ReplaceAll(c.cfg.Name, "\n", " "), "\r", " "), strings.ReplaceAll(strings.ReplaceAll(r.URL.Path, "\n", " "), "\r", " "), strings.ReplaceAll(strings.ReplaceAll(err.Error(), "\n", " "), "\r", " "))
		regionUnavailable(w)
	}
	proxy.ServeHTTP(w, r)
}

func infoFromMap(value map[string]any) WorkspaceInfo {
	var out WorkspaceInfo
	out.Name, _ = value["name"].(string)
	out.Template, _ = value["template"].(string)
	out.TemplateVersion, _ = value["templateVersion"].(string)
	out.TemplateActiveVersion, _ = value["templateActiveVersion"].(string)
	out.TemplateUpdateAvailable, _ = value["templateUpdateAvailable"].(bool)
	out.Phase, _ = value["phase"].(string)
	out.Image, _ = value["image"].(string)
	out.Owner, _ = value["owner"].(string)
	out.WorkspacePath, _ = value["workspacePath"].(string)
	out.WorkspaceUser, _ = value["workspaceUser"].(string)
	out.Persistent, _ = value["persistent"].(bool)
	out.BrowserVSCode, _ = value["browserVSCode"].(bool)
	out.JupyterLab, _ = value["jupyterLab"].(bool)
	if raw, ok := value["apps"].([]any); ok {
		out.Apps = make([]string, 0, len(raw))
		for _, item := range raw {
			if app, ok := item.(string); ok {
				out.Apps = append(out.Apps, app)
			}
		}
	}
	if raw, ok := value["createdAt"].(string); ok {
		out.CreatedAt, _ = time.Parse(time.RFC3339, raw)
	}
	if raw, ok := value["access"]; ok && raw != nil {
		if data, err := json.Marshal(raw); err == nil {
			var access k8s.WorkspaceAccess
			if json.Unmarshal(data, &access) == nil {
				out.Access = &access
			}
		}
	}
	return out
}

func SortWorkspaces(list []k8s.Workspace) {
	sort.Slice(list, func(i, j int) bool {
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

func IsNotFound(err error) bool {
	var httpErr *HTTPError
	return errors.As(err, &httpErr) && (httpErr.Status == http.StatusNotFound || httpErr.Status == http.StatusForbidden)
}
