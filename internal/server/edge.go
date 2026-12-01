package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"poddy/internal/region"
)

const edgeCookieAge = 12 * 60 * 60

func edgeCookieName(route string, port int) string {
	if route == region.EdgeRoutePort {
		return "poddy_edge_port_" + strconv.Itoa(port)
	}
	return "poddy_edge_" + route
}

// isEdgePath reports whether a region edge may serve this data-plane path. The
// region auth middleware lets these paths through, and each handler verifies a
// signed edge ticket before doing any work.
func isEdgePath(path string) bool {
	if path == "/ws" {
		return true
	}
	route, _ := edgeRouteForPath(path)
	return route != ""
}

func edgeRouteForPath(path string) (string, int) {
	if path == "/ws" {
		return region.EdgeRouteTerminal, 0
	}
	const prefix = "/api/workspaces/"
	if !strings.HasPrefix(path, prefix) {
		return "", 0
	}
	rest := strings.TrimPrefix(path, prefix)
	slash := strings.Index(rest, "/")
	if slash < 0 {
		return "", 0
	}
	tail := rest[slash:]
	switch {
	case tail == "/code" || strings.HasPrefix(tail, "/code/"):
		return region.EdgeRouteCode, 0
	case tail == "/lab" || strings.HasPrefix(tail, "/lab/"):
		return region.EdgeRouteLab, 0
	}
	if strings.HasPrefix(tail, "/ports/") {
		rest := strings.TrimPrefix(tail, "/ports/")
		portText := strings.SplitN(rest, "/", 2)[0]
		port, err := strconv.Atoi(portText)
		if err == nil && port >= 1 && port <= 65535 {
			return region.EdgeRoutePort, port
		}
	}
	return "", 0
}

func (s *Server) edgeToken(r *http.Request, route string, port int) string {
	if token := strings.TrimSpace(r.URL.Query().Get("edge")); token != "" {
		return token
	}
	if cookie, err := r.Cookie(edgeCookieName(route, port)); err == nil {
		return strings.TrimSpace(cookie.Value)
	}
	return ""
}

// edgeRequest validates a workspace-scoped edge ticket. When a ticket arrives
// in the query string for a normal GET, it is promoted to an HttpOnly cookie
// and the browser is redirected to the same URL without the ticket.
//
// handled is true when the response has already been written (invalid ticket or
// ticket-to-cookie redirect). A false handled with a non-empty claims means the
// caller may serve the request.
func (s *Server) edgeRequest(w http.ResponseWriter, r *http.Request, workspace, route string, port int) (region.EdgeClaims, bool) {
	token := s.edgeToken(r, route, port)
	if token == "" {
		return region.EdgeClaims{}, false
	}
	claims, err := region.VerifyEdgeTicket(s.RegionKey, token)
	if err != nil || claims.Region != s.RegionName || claims.Workspace != workspace || claims.Route != route || (route == region.EdgeRoutePort && claims.Port != port) {
		http.Error(w, "invalid edge ticket", http.StatusUnauthorized)
		return region.EdgeClaims{}, true
	}
	fromQuery := strings.TrimSpace(r.URL.Query().Get("edge")) != "" || strings.TrimSpace(r.URL.Query().Get("ticket")) != ""
	if fromQuery && r.Method == http.MethodGet && r.Header.Get("Upgrade") == "" && route != region.EdgeRouteTerminal && route != region.EdgeRouteDesktop {
		s.setEdgeCookie(w, r, token, workspace, route, port)
		target := *r.URL
		query := target.Query()
		query.Del("edge")
		query.Del("ticket")
		target.RawQuery = query.Encode()
		http.Redirect(w, r, target.RequestURI(), http.StatusSeeOther) // #nosec G710 -- Only a relative request URI is used.
		return claims, true
	}
	return claims, false
}

func (s *Server) setEdgeCookie(w http.ResponseWriter, r *http.Request, token, workspace, route string, port int) {
	// #nosec G124 -- HttpOnly, SameSite and conditional Secure are set below.
	http.SetCookie(w, &http.Cookie{
		Name:     edgeCookieName(route, port),
		Value:    token,
		Path:     "/api/workspaces/" + url.PathEscape(workspace) + "/",
		MaxAge:   edgeCookieAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureRequest(r),
	})
}

func edgeURL(base, path string, query url.Values) (string, error) {
	target, err := url.Parse(strings.TrimSpace(base))
	if err != nil || target.Scheme == "" || target.Host == "" {
		return "", errInvalidEdgeURL
	}
	target.Path = strings.TrimRight(target.Path, "/") + path
	target.RawQuery = query.Encode()
	target.Fragment = ""
	return target.String(), nil
}

var errInvalidEdgeURL = &edgeURLError{}

type edgeURLError struct{}

func (*edgeURLError) Error() string { return "invalid region edge URL" }

func (s *Server) edgeRedirectTarget(cfg region.Config, workspace, route string, port int, user string, r *http.Request) (string, bool) {
	ticket, err := region.SignEdgeTicket(cfg.Key, region.EdgeClaims{
		Region:    cfg.Name,
		Workspace: workspace,
		Route:     route,
		Port:      port,
		User:      user,
		Expires:   edgeTicketExpiry(route).Unix(),
	})
	if err != nil {
		return "", false
	}
	query := r.URL.Query()
	query.Del("token")
	query.Del("ticket")
	query.Del("edge")
	query.Set("edge", ticket)
	target, err := edgeURL(cfg.EdgeURL, r.URL.Path, query)
	if err != nil {
		return "", false
	}
	return target, true
}

func edgeTicketExpiry(route string) time.Time {
	ttl := 12 * time.Hour
	switch route {
	case region.EdgeRouteTerminal:
		ttl = time.Hour
	case region.EdgeRoutePort:
		ttl = 4 * time.Hour
	}
	return time.Now().Add(ttl)
}

// workspaceEdge returns a short-lived regional edge WebSocket URL for the
// terminal. Browser IDE and port URLs are redirects issued directly by
// proxyWorkspace; the terminal page needs an explicit URL so it can connect to
// the region instead of relaying through the hub.
func (s *Server) workspaceEdge(w http.ResponseWriter, r *http.Request) {
	if s.Regions == nil {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	if kind := strings.TrimSpace(r.URL.Query().Get("kind")); kind != "terminal" {
		http.Error(w, "unsupported edge kind", http.StatusBadRequest)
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
	identity := s.hubIdentity(id, s.isAdmin(id, cfg))
	regionCfg, info, err := s.Regions.FindWorkspace(r.Context(), name, identity)
	if err != nil {
		writeRegionError(w, err)
		return
	}
	if regionCfg.EdgeURL == "" {
		http.Error(w, "edge is not configured for this region", http.StatusNotFound)
		return
	}
	allowed := (info.Access != nil && info.Access.Allowed) || (info.Owner != "" && strings.EqualFold(info.Owner, ownerID(id.User)))
	if !allowed {
		http.Error(w, "workspace not found", http.StatusNotFound)
		return
	}
	ticket, err := region.SignEdgeTicket(regionCfg.Key, region.EdgeClaims{
		Region:    regionCfg.Name,
		Workspace: name,
		Route:     region.EdgeRouteTerminal,
		User:      ownerID(id.User),
		Expires:   edgeTicketExpiry(region.EdgeRouteTerminal).Unix(),
	})
	if err != nil {
		http.Error(w, "cannot create edge ticket", http.StatusInternalServerError)
		return
	}
	target, err := edgeURL(regionCfg.EdgeURL, "/ws", url.Values{"name": {name}})
	if err != nil {
		http.Error(w, "invalid region edge URL", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"url": target, "ticket": ticket})
}
