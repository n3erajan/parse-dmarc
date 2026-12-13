package api

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/goccy/go-json"
)

// sessionCookieName carries the dashboard session token. The cookie is
// HttpOnly so page scripts cannot read it, SameSite=Lax so cross-site
// requests do not send it, and Secure whenever the request arrived over
// HTTPS (directly or through a proxy that sets X-Forwarded-Proto).
const sessionCookieName = "pdmarc_session"

// sessionTTL bounds an idle session. Every authenticated request slides it
// forward, so an operator who keeps working is not signed out mid-task,
// while an abandoned session stops working on its own.
const sessionTTL = 24 * time.Hour

type session struct {
	username string
	expires  time.Time
}

// sessionStore keeps sessions in memory. A restart signs everyone out,
// which is acceptable for a single-operator dashboard and avoids writing
// bearer tokens to disk.
type sessionStore struct {
	mu       sync.Mutex
	sessions map[string]session
}

func newSessionStore() *sessionStore {
	return &sessionStore{sessions: make(map[string]session)}
}

// create mints a random 256-bit token for username.
func (st *sessionStore) create(username string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)

	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	st.sessions[token] = session{username: username, expires: time.Now().Add(sessionTTL)}
	return token, nil
}

// get returns the session's username and slides its expiry forward. An
// unknown or expired token reports ok=false.
func (st *sessionStore) get(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	now := time.Now()
	st.mu.Lock()
	defer st.mu.Unlock()
	entry, ok := st.sessions[token]
	if !ok {
		return "", false
	}
	if now.After(entry.expires) {
		delete(st.sessions, token)
		return "", false
	}
	entry.expires = now.Add(sessionTTL)
	st.sessions[token] = entry
	return entry.username, true
}

func (st *sessionStore) delete(token string) {
	if token == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.sessions, token)
}

// sweepLocked drops expired sessions; callers hold the lock. It runs on
// create only, which bounds the map without a background goroutine.
func (st *sessionStore) sweepLocked() {
	if len(st.sessions) < 64 {
		return
	}
	now := time.Now()
	for token, entry := range st.sessions {
		if now.After(entry.expires) {
			delete(st.sessions, token)
		}
	}
}

// loginLimiter slows password guessing: a client that fails repeatedly is
// refused for a short window. It is in-memory and per-process, which is
// enough for the single-instance dashboard this server is.
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

const (
	loginMaxFailures = 8
	loginFailWindow  = 5 * time.Minute
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: make(map[string][]time.Time)}
}

func (l *loginLimiter) allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.failures[key][:0]
	for _, at := range l.failures[key] {
		if now.Sub(at) < loginFailWindow {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, key)
		return true
	}
	l.failures[key] = kept
	return len(kept) < loginMaxFailures
}

func (l *loginLimiter) recordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[key] = append(l.failures[key], time.Now())
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// clientKey identifies the caller for rate limiting: the TCP peer, or the
// first X-Forwarded-For hop when a reverse proxy terminates the connection.
func clientKey(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// sessionToken reads the session cookie from a request.
func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// isHTTPS reports whether the browser reached this server over TLS, either
// directly or through a proxy that names the original scheme.
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// setSessionCookie issues the session cookie.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		Expires:  time.Now().Add(sessionTTL),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie expires the session cookie in the browser.
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// sessionState is what the login page and the app ask for: whether auth is
// configured at all, which sign-in methods are available, whether this
// client is signed in, and as whom.
type sessionState struct {
	Authenticated     bool   `json:"authenticated"`
	AuthRequired      bool   `json:"auth_required"`
	Username          string `json:"username,omitempty"`
	SSOEnabled        bool   `json:"sso_enabled"`
	SSOLabel          string `json:"sso_label,omitempty"`
	LocalLoginEnabled bool   `json:"local_login_enabled"`
}

func (s *Server) currentSessionState(r *http.Request) sessionState {
	if !s.authEnabled() {
		return sessionState{Authenticated: true, AuthRequired: false}
	}
	state := sessionState{
		AuthRequired:      true,
		SSOEnabled:        s.ssoEnabled(),
		SSOLabel:          s.oidcCfg.ButtonLabel,
		LocalLoginEnabled: s.localLoginEnabled(),
	}
	if username, ok := s.sessions.get(sessionToken(r)); ok {
		state.Authenticated = true
		state.Username = username
		return state
	}
	if s.basicAuthOK(r) {
		state.Authenticated = true
		state.Username = s.authUsername
	}
	return state
}

// handleSession tells the frontend whether to show the login page. It
// answers 200 either way: "signed out" is a valid state, not an error.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.writeJSON(w, s.currentSessionState(r))
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin checks credentials, mints a session and sets the cookie.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authEnabled() {
		s.writeJSON(w, sessionState{Authenticated: true, AuthRequired: false})
		return
	}
	if !s.localLoginEnabled() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"local login is disabled; sign in through SSO"}`))
		return
	}

	client := clientKey(r)
	if !s.loginLimiter.allowed(client) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"too many attempts, try again in a few minutes"}`))
		return
	}

	var req loginRequest
	body := http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid request"}`))
		return
	}

	if !s.credentialsOK(req.Username, req.Password) {
		s.loginLimiter.recordFailure(client)
		s.log.Warn().Str("client", client).Msg("dashboard login failed")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid username or password"}`))
		return
	}

	token, err := s.sessions.create(s.authUsername)
	if err != nil {
		s.log.Error().Err(err).Msg("failed to create dashboard session")
		http.Error(w, "session unavailable", http.StatusInternalServerError)
		return
	}
	s.loginLimiter.reset(client)
	setSessionCookie(w, r, token)
	s.log.Info().Str("user", s.authUsername).Str("client", client).Msg("dashboard login")
	s.writeJSON(w, sessionState{
		Authenticated:     true,
		AuthRequired:      true,
		Username:          s.authUsername,
		SSOEnabled:        s.ssoEnabled(),
		SSOLabel:          s.oidcCfg.ButtonLabel,
		LocalLoginEnabled: true,
	})
}

// handleLogout drops the server-side session and expires the cookie.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.sessions.delete(sessionToken(r))
	clearSessionCookie(w, r)
	s.writeJSON(w, sessionState{
		Authenticated:     false,
		AuthRequired:      s.authEnabled(),
		SSOEnabled:        s.ssoEnabled(),
		SSOLabel:          s.oidcCfg.ButtonLabel,
		LocalLoginEnabled: s.localLoginEnabled(),
	})
}
