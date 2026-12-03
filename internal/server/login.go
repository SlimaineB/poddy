package server

import (
	"html/template"
	"net/http"

	"poddy/internal/metadata"
)

type loginData struct {
	Next         string
	Error        string
	OIDC         bool
	TokenEnabled bool
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.serveLogin(w, "/", "", http.StatusOK)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	next := safeNext(r.FormValue("next"))
	if s.Token == "" {
		s.auditEvent(r, metadata.Event{Action: "auth.login", Outcome: "denied", Actor: "token", ActorType: "token", Error: "token sign-in is disabled"})
		s.serveLogin(w, next, "Token sign-in is disabled.", http.StatusUnauthorized)
		return
	}
	token := r.FormValue("token")
	if !tokenEqual(token, s.Token) {
		s.auditEvent(r, metadata.Event{Action: "auth.login", Outcome: "denied", Actor: "token", ActorType: "token", Error: "invalid token"})
		s.serveLogin(w, next, "Invalid token", http.StatusUnauthorized)
		return
	}

	s.auditEvent(r, metadata.Event{Action: "auth.login", Outcome: "success", Actor: "token", ActorType: "token"})
	http.SetCookie(w, s.cookie(token, secureRequest(r)))
	// codeql[go/unvalidated-url-redirection] next is restricted to a local path by safeNext.
	http.Redirect(w, r, next, http.StatusSeeOther) // #nosec G710 -- next is restricted to a local path.
}

func (s *Server) serveLogin(w http.ResponseWriter, next, message string, status int) {
	tpl, err := template.ParseFS(s.WebFS, "login.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = tpl.Execute(w, loginData{
		Next:         next,
		Error:        message,
		OIDC:         s.OIDC.Load() != nil,
		TokenEnabled: s.Token != "",
	})
}
