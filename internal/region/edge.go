package region

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	EdgeRouteCode     = "code"
	EdgeRouteLab      = "lab"
	EdgeRouteTerminal = "terminal"
	EdgeRouteDesktop  = "desktop"
	EdgeRoutePort     = "port"

	edgeTicketTTL = 15 * time.Minute
)

var ErrInvalidEdgeTicket = errors.New("invalid region edge ticket")

// EdgeClaims is a short-lived, workspace-scoped bearer token issued by the
// central hub and verified by a region edge. It is deliberately not an
// Identity: the edge only accepts it on data-plane routes, never on the region
// control-plane API.
type EdgeClaims struct {
	Region    string `json:"region"`
	Workspace string `json:"workspace"`
	Route     string `json:"route"`
	Port      int    `json:"port,omitempty"`
	User      string `json:"user,omitempty"`
	Expires   int64  `json:"exp"`
}

func SignEdgeTicket(key string, claims EdgeClaims) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("region key is empty")
	}
	claims.Region = strings.TrimSpace(claims.Region)
	claims.Workspace = strings.TrimSpace(claims.Workspace)
	claims.Route = strings.TrimSpace(claims.Route)
	claims.User = strings.TrimSpace(claims.User)
	if claims.Region == "" || claims.Workspace == "" || claims.Route == "" {
		return "", errors.New("edge ticket region, workspace, and route are required")
	}
	if claims.Route == EdgeRoutePort && (claims.Port < 1 || claims.Port > 65535) {
		return "", errors.New("edge ticket port is invalid")
	}
	if claims.Expires == 0 {
		claims.Expires = time.Now().Add(edgeTicketTTL).Unix()
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + signEdge(key, body), nil
}

func VerifyEdgeTicket(key, token string) (EdgeClaims, error) {
	var claims EdgeClaims
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 {
		return claims, ErrInvalidEdgeTicket
	}
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(got) == 0 || !hmac.Equal(got, rawEdgeMAC(key, parts[0])) {
		return claims, ErrInvalidEdgeTicket
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, ErrInvalidEdgeTicket
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return claims, ErrInvalidEdgeTicket
	}
	if claims.Region == "" || claims.Workspace == "" || claims.Route == "" {
		return claims, ErrInvalidEdgeTicket
	}
	if claims.Route == EdgeRoutePort && (claims.Port < 1 || claims.Port > 65535) {
		return claims, ErrInvalidEdgeTicket
	}
	if claims.Expires == 0 || time.Now().After(time.Unix(claims.Expires, 0)) {
		return claims, ErrInvalidEdgeTicket
	}
	return claims, nil
}

func signEdge(key, body string) string {
	return base64.RawURLEncoding.EncodeToString(rawEdgeMAC(key, body))
}

func rawEdgeMAC(key, body string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("edge:" + body))
	return mac.Sum(nil)
}
