package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/Dvorinka/DiffOtter/internal/oidc"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"golang.org/x/oauth2"
)

// oidcStore is the persistence surface needed to resolve OIDC identities to
// principals and check revocation on every session-authenticated request.
type oidcStore interface {
	GetPrincipalByOIDC(ctx context.Context, issuer, subject string) (*store.Principal, error)
	GetPrincipal(ctx context.Context, id store.ID) (*store.Principal, error)
	ListEffectiveMemberships(ctx context.Context, principalID store.ID) ([]*store.Membership, error)
}

// handleOIDCLogin starts the authorization code flow: it generates state,
// nonce, and a PKCE verifier, stores them single-use, and redirects to the
// identity provider.
func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidcProvider == nil {
		writeProblem(w, NotFound(routeOf(r), "single sign-on is not configured"))
		return
	}
	state, err := oidc.GenerateRandom(32)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "generate state"))
		return
	}
	nonce, err := oidc.GenerateRandom(32)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), "generate nonce"))
		return
	}
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	s.oidcStates.Save(state, nonce, verifier)

	// Derive the redirect URL from the request when not explicitly configured.
	if s.oidcRedirectURL == "" {
		s.oidcProvider.SetRedirectURL(deriveRedirectURL(r))
	}
	http.Redirect(w, r, s.oidcProvider.LoginURL(state, nonce, challenge), http.StatusFound)
}

// handleOIDCCallback completes the authorization code flow: it consumes the
// single-use state, exchanges the code, verifies the ID token, maps the
// (issuer, subject) pair to an existing principal, and sets the session and
// CSRF cookies.
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidcProvider == nil {
		writeProblem(w, NotFound(routeOf(r), "single sign-on is not configured"))
		return
	}
	event := s.newAuditEvent(r, "auth.oidc.login", "session", "oidc", store.AuditOutcomeFailure)
	event.Detail["method"] = "oidc"
	event.Detail["reason"] = "callback_failed"
	defer func() { s.recordAudit(r, event) }()
	q := r.URL.Query()
	if q.Get("error") != "" {
		event.Detail["reason"] = "identity_provider_error"
		writeProblem(w, Unauthorized(routeOf(r), "identity provider returned an error"))
		return
	}
	state := q.Get("state")
	code := q.Get("code")
	if state == "" || code == "" {
		event.Detail["reason"] = "invalid_request"
		writeProblem(w, Unauthorized(routeOf(r), "missing state or code"))
		return
	}
	nonce, verifier, ok := s.oidcStates.Consume(state)
	if !ok {
		// Unknown, expired, or already-consumed state: replay fails.
		event.Detail["reason"] = "invalid_state"
		writeProblem(w, Unauthorized(routeOf(r), "invalid or expired state"))
		return
	}
	claims, err := s.oidcProvider.Exchange(r.Context(), code, verifier, nonce)
	if err != nil {
		event.Detail["reason"] = "identity_exchange_failed"
		writeProblem(w, Unauthorized(routeOf(r), "token validation failed"))
		return
	}
	// Map only by exact (issuer, subject) to an existing principal. Never by
	// email or name.
	ts, ok := s.store.(oidcStore)
	if !ok {
		event.Detail["reason"] = "store_unavailable"
		writeProblem(w, internalServerError(routeOf(r), "store does not support principals"))
		return
	}
	principal, err := ts.GetPrincipalByOIDC(r.Context(), claims.Issuer, claims.Subject)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			event.Detail["reason"] = "principal_not_linked"
			writeProblem(w, Forbidden(routeOf(r), "no principal is linked to this identity"))
			return
		}
		event.Detail["reason"] = "principal_lookup_failed"
		writeProblem(w, internalServerError(routeOf(r), "resolve principal"))
		return
	}
	if principal.RevokedAt != nil {
		event.PrincipalID = principal.ID
		event.PrincipalName = principal.Name
		event.Detail["reason"] = "principal_revoked"
		writeProblem(w, Forbidden(routeOf(r), "principal is revoked"))
		return
	}
	value, expiry := s.oidcSessions.NewSession(string(principal.ID))
	csrfToken, err := oidc.NewCSRFToken()
	if err != nil {
		event.PrincipalID = principal.ID
		event.PrincipalName = principal.Name
		event.Detail["reason"] = "session_setup_failed"
		writeProblem(w, internalServerError(routeOf(r), "generate csrf token"))
		return
	}
	event.Outcome = store.AuditOutcomeSuccess
	event.PrincipalID = principal.ID
	event.PrincipalName = principal.Name
	delete(event.Detail, "reason")
	http.SetCookie(w, s.oidcSessions.SessionCookie(value, expiry))
	http.SetCookie(w, s.oidcSessions.CSRFCookie(csrfToken))
	http.Redirect(w, r, "/", http.StatusFound)
}

// handleOIDCLogout clears the session and CSRF cookies. It is a POST and is
// CSRF-protected by the route wrapper when a session cookie is present.
func (s *Server) handleOIDCLogout(w http.ResponseWriter, r *http.Request) {
	caller := s.authenticateSession(r)
	event := s.newAuditEventForCaller(r, caller, "auth.oidc.logout", "session", "oidc", store.AuditOutcomeFailure)
	event.Detail["method"] = "oidc"
	if caller != nil {
		event.Outcome = store.AuditOutcomeSuccess
	} else {
		event.Detail["reason"] = "session_invalid"
	}
	defer func() { s.recordAudit(r, event) }()
	if s.oidcSessions != nil {
		http.SetCookie(w, s.oidcSessions.ClearSessionCookie())
		http.SetCookie(w, s.oidcSessions.ClearCSRFCookie())
	}
	w.WriteHeader(http.StatusNoContent)
}

// deriveRedirectURL builds the callback URL from the incoming request when
// the operator has not configured an explicit redirect URL.
func deriveRedirectURL(r *http.Request) string {
	scheme := "https"
	if r.TLS == nil {
		scheme = "http"
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + "/v1/auth/oidc/callback"
}

// authenticateSession resolves the session cookie to a caller, checking
// principal revocation on every request. It returns nil when no valid session
// cookie is present.
func (s *Server) authenticateSession(r *http.Request) *caller {
	if s.oidcSessions == nil || !s.teamMode {
		return nil
	}
	cookie, err := r.Cookie(oidc.SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	principalID, ok := s.oidcSessions.ValidateSession(cookie.Value)
	if !ok {
		return nil
	}
	ts, ok := s.store.(oidcStore)
	if !ok {
		return nil
	}
	// Revocation takes effect on the next request: re-resolve the principal.
	p, err := ts.GetPrincipal(r.Context(), store.ID(principalID))
	if err != nil || p.RevokedAt != nil {
		return nil
	}
	memberships, err := ts.ListEffectiveMemberships(r.Context(), p.ID)
	if err != nil {
		return nil
	}
	c := &caller{ID: string(p.ID), Name: p.Name}
	for _, m := range memberships {
		c.Memberships = append(c.Memberships, *m)
	}
	return c
}

// sessionCookiePresent reports whether the request carries a session cookie.
func (s *Server) sessionCookiePresent(r *http.Request) bool {
	if s.oidcSessions == nil {
		return false
	}
	cookie, err := r.Cookie(oidc.SessionCookieName)
	return err == nil && cookie.Value != ""
}

// checkCSRF enforces the double-submit CSRF check for cookie-authenticated
// unsafe methods. Bearer-token requests are exempt.
func (s *Server) checkCSRF(r *http.Request) *Problem {
	if !oidc.IsUnsafeMethod(r.Method) {
		return nil
	}
	cookie, err := r.Cookie(oidc.CSRFCookieName)
	if err != nil {
		return Forbidden(routeOf(r), "missing CSRF cookie")
	}
	header := r.Header.Get(oidc.CSRFHeaderName)
	if !oidc.ValidateCSRF(cookie.Value, header) {
		return Forbidden(routeOf(r), "CSRF token mismatch")
	}
	return nil
}
