package httpapi

import (
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
)

// Headers that the Home Assistant ingress proxy sets for the signed-in user.
const (
	ingressUserIDHeader      = "X-Remote-User-Id"
	ingressUserNameHeader    = "X-Remote-User-Name"
	ingressDisplayNameHeader = "X-Remote-User-Display-Name"
	ingressGroupsHeader      = "X-Remote-User-Groups"
)

// IngressOptions switch the add-on form to Home Assistant sign-in. Only the
// ingress proxy at Peer may send requests, and it names the user in headers.
type IngressOptions struct {
	Peer   string             // "172.30.32.2"
	Admins auth.AdminResolver // asked only when the groups header is missing
}

// ingressAuth signs the Home Assistant user of an ingress request in and hands
// the request on with that user's session cookie.
func ingressAuth(manager *auth.Manager, opts IngressOptions, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The health answer is open on every form. The Supervisor watchdog, the
		// container health check and the companion ask it from other addresses.
		if r.URL.Path == "/api/v1/health" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if host != opts.Peer {
			writeError(w, http.StatusForbidden, "ingress_only", "Diese Adresse ist nur über den Zugang von Home Assistant erlaubt")
			return
		}
		userID := strings.TrimSpace(r.Header.Get(ingressUserIDHeader))
		if userID == "" {
			writeError(w, http.StatusUnauthorized, "ingress_user_missing", "Home Assistant hat keinen Benutzer gemeldet")
			return
		}
		cookieName := sessionCookieName(isSecureRequest(r))
		if cookie, err := r.Cookie(cookieName); err == nil {
			if session, ok := manager.Session(cookie.Value); ok && session.Via == auth.ViaIngress && session.User.HAUserID == userID {
				next.ServeHTTP(w, r)
				return
			}
		}

		admin := false
		if groups := r.Header.Values(ingressGroupsHeader); len(groups) > 0 {
			admin = auth.GroupsAreAdmin(strings.Join(groups, ","))
		} else if opts.Admins != nil {
			admin = opts.Admins.IsAdmin(r.Context(), userID, r.Header.Get(ingressUserNameHeader))
		}
		session, err := manager.IngressSession(auth.HAIdentity{
			UserID:   userID,
			Username: r.Header.Get(ingressUserNameHeader),
			Name:     r.Header.Get(ingressDisplayNameHeader),
			Admin:    admin,
		})
		if errors.Is(err, auth.ErrAccountDisabled) {
			writeError(w, http.StatusForbidden, "account_disabled", "Das Konto ist gesperrt")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "ingress_login_failed", "Anmeldung über Home Assistant konnte nicht gespeichert werden")
			return
		}
		setSessionCookie(w, r, session)
		replaceRequestCookie(r, cookieName, session.CookieValue())
		next.ServeHTTP(w, r)
	})
}

// replaceRequestCookie swaps the cookie name in the request for value, so the
// handlers behind the middleware see the new session.
func replaceRequestCookie(r *http.Request, name, value string) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, cookie := range cookies {
		if cookie.Name != name {
			r.AddCookie(cookie)
		}
	}
	r.AddCookie(&http.Cookie{Name: name, Value: value})
}
