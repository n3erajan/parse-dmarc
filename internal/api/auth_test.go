package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

func authTestServer(t *testing.T, opts ...Option) *Server {
	t.Helper()
	log := zerolog.Nop()
	return NewServer(nil, "127.0.0.1", 0, nil, &log, VersionInfo{}, opts...)
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func authRequest(handler http.Handler, method, path, username, password string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// Without credentials configured the dashboard stays open, exactly as it
// behaved before auth existed: existing installs must not break on upgrade.
func TestAuthMiddlewareDisabledByDefault(t *testing.T) {
	srv := authTestServer(t)
	rec := authRequest(srv.authMiddleware(okHandler()), "GET", "/api/statistics", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with auth unconfigured", rec.Code)
	}
}

// The SPA shell must stay public so the login page can load; only the API
// and metrics are protected.
func TestAuthMiddlewareLeavesAppShellOpen(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.authMiddleware(okHandler())

	for _, path := range []string{"/", "/index.html", "/assets/app.js"} {
		if rec := authRequest(handler, "GET", path, "", ""); rec.Code != http.StatusOK {
			t.Errorf("%s without credentials: status = %d, want 200 (login page must load)", path, rec.Code)
		}
	}
}

// An unauthenticated API call answers JSON 401 with no WWW-Authenticate,
// so browsers show the app's own login page instead of a native dialog.
func TestAuthMiddlewareAPIUnauthorizedIsNotBasicChallenge(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.authMiddleware(okHandler())

	rec := authRequest(handler, "GET", "/api/statistics", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if challenge := rec.Header().Get("WWW-Authenticate"); challenge != "" {
		t.Fatalf("WWW-Authenticate = %q, want none (a challenge triggers the browser popup)", challenge)
	}
}

func TestAuthMiddlewareBasicFallback(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.authMiddleware(okHandler())

	if rec := authRequest(handler, "GET", "/api/statistics", "admin", "wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: status = %d, want 401", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/api/statistics", "someone", "s3cret"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong user: status = %d, want 401", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/api/statistics", "admin", "s3cret"); rec.Code != http.StatusOK {
		t.Errorf("correct credentials: status = %d, want 200", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/metrics", "admin", "s3cret"); rec.Code != http.StatusOK {
		t.Errorf("metrics with basic credentials: status = %d, want 200", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("/healthz without credentials: status = %d, want 200 (probe exemption)", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/readyz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("/readyz without credentials: status = %d, want 200 (probe exemption)", rec.Code)
	}
}

func doLogin(t *testing.T, srv *Server, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(loginRequest{Username: username, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(string(body)))
	req.RemoteAddr = "198.51.100.7:4000"
	rec := httptest.NewRecorder()
	srv.handleLogin(rec, req)
	return rec
}

func TestLoginCreatesSessionAndLogoutEndsIt(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.authMiddleware(okHandler())

	rec := doLogin(t, srv, "admin", "s3cret")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("login must set the %s cookie, got %v", sessionCookieName, cookies)
	}
	cookie := cookies[0]
	if !cookie.HttpOnly {
		t.Error("session cookie must be HttpOnly")
	}

	// The cookie alone authenticates API calls.
	req := httptest.NewRequest("GET", "/api/statistics", nil)
	req.AddCookie(cookie)
	authed := httptest.NewRecorder()
	handler.ServeHTTP(authed, req)
	if authed.Code != http.StatusOK {
		t.Fatalf("API with session cookie: status = %d, want 200", authed.Code)
	}

	// Logout drops the server-side session.
	logout := httptest.NewRequest("POST", "/api/logout", nil)
	logout.AddCookie(cookie)
	logoutRec := httptest.NewRecorder()
	srv.handleLogout(logoutRec, logout)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, want 200", logoutRec.Code)
	}
	afterLogout := httptest.NewRecorder()
	handler.ServeHTTP(afterLogout, req)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("API after logout: status = %d, want 401", afterLogout.Code)
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))

	if rec := doLogin(t, srv, "admin", "wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: status = %d, want 401", rec.Code)
	}
	if rec := doLogin(t, srv, "someone", "s3cret"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong user: status = %d, want 401", rec.Code)
	}
	if cookies := doLogin(t, srv, "admin", "wrong").Result().Cookies(); len(cookies) != 0 {
		t.Errorf("failed login must not set a cookie, got %v", cookies)
	}
}

func TestLoginRateLimited(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	var last int
	for range loginMaxFailures + 2 {
		last = doLogin(t, srv, "admin", "wrong").Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after %d failures status = %d, want 429", loginMaxFailures+2, last)
	}
}

func TestSessionEndpointState(t *testing.T) {
	// Auth disabled: the frontend is told to go straight to the dashboard.
	srv := authTestServer(t)
	rec := httptest.NewRecorder()
	srv.handleSession(rec, httptest.NewRequest("GET", "/api/session", nil))
	var state sessionState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Authenticated || state.AuthRequired {
		t.Fatalf("auth disabled state = %+v, want authenticated without requiring login", state)
	}

	// Auth enabled and signed out: 200 with authenticated=false.
	srv = authTestServer(t, WithAuth("admin", "s3cret", ""))
	rec = httptest.NewRecorder()
	srv.handleSession(rec, httptest.NewRequest("GET", "/api/session", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("signed-out session status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Authenticated || !state.AuthRequired {
		t.Fatalf("signed-out state = %+v, want unauthenticated with login required", state)
	}
}

func TestAuthMiddlewareBcryptPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	// The plaintext field is set too on purpose: the hash must win.
	srv := authTestServer(t, WithAuth("admin", "plaintext-is-ignored", string(hash)))
	handler := srv.authMiddleware(okHandler())

	if rec := authRequest(handler, "GET", "/api/statistics", "admin", "plaintext-is-ignored"); rec.Code != http.StatusUnauthorized {
		t.Errorf("plaintext password must not work when a hash is set: status = %d, want 401", rec.Code)
	}
	if rec := doLogin(t, srv, "admin", "s3cret"); rec.Code != http.StatusOK {
		t.Errorf("bcrypt login: status = %d, want 200", rec.Code)
	}
}

func TestAuthConfigError(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
		want bool // wantErr
	}{
		{"nothing configured", nil, false},
		{"username and password", []Option{WithAuth("admin", "s3cret", "")}, false},
		{"username only", []Option{WithAuth("admin", "", "")}, true},
		{"password only", []Option{WithAuth("", "s3cret", "")}, true},
		{"hash only", []Option{WithAuth("", "", "$2a$04$abcdefghijklmnopqrstuuW6q0sQ0m0m0m0m0m0m0m0m0m0m0")}, true},
		{"malformed hash", []Option{WithAuth("admin", "", "not-a-bcrypt-hash")}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := authTestServer(t, tc.opts...)
			err := srv.authConfigError()
			if tc.want && err == nil {
				t.Fatal("want an error for this credential shape, got nil")
			}
			if !tc.want && err != nil {
				t.Fatalf("want no error, got %v", err)
			}
		})
	}
}

// A browser preflight carries no credentials by design; with CORS outside
// auth (the chain Start builds) it must still be answered.
func TestAuthDoesNotBlockCORSPreflight(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.corsMiddleware(srv.authMiddleware(okHandler()))

	rec := authRequest(handler, "OPTIONS", "/api/statistics", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("preflight: status = %d, want 200", rec.Code)
	}
	if allow := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(allow, "Authorization") {
		t.Fatalf("preflight must allow the Authorization header, got %q", allow)
	}
}
