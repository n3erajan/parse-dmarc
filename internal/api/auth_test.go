package api

import (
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

func TestAuthMiddlewarePlaintextPassword(t *testing.T) {
	srv := authTestServer(t, WithAuth("admin", "s3cret", ""))
	handler := srv.authMiddleware(okHandler())

	if rec := authRequest(handler, "GET", "/api/statistics", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credentials: status = %d, want 401", rec.Code)
	} else if challenge := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(challenge, "Basic") {
		t.Errorf("no credentials: WWW-Authenticate = %q, want a Basic challenge", challenge)
	}
	if rec := authRequest(handler, "GET", "/api/statistics", "admin", "wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: status = %d, want 401", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/api/statistics", "someone", "s3cret"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong user: status = %d, want 401", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/api/statistics", "admin", "s3cret"); rec.Code != http.StatusOK {
		t.Errorf("correct credentials: status = %d, want 200", rec.Code)
	}
	// Probes carry no data and cannot carry a password: they stay open.
	if rec := authRequest(handler, "GET", "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("/healthz without credentials: status = %d, want 200 (probe exemption)", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/readyz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("/readyz without credentials: status = %d, want 200 (probe exemption)", rec.Code)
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

	if rec := authRequest(handler, "GET", "/", "admin", "plaintext-is-ignored"); rec.Code != http.StatusUnauthorized {
		t.Errorf("plaintext password must not work when a hash is set: status = %d, want 401", rec.Code)
	}
	if rec := authRequest(handler, "GET", "/", "admin", "s3cret"); rec.Code != http.StatusOK {
		t.Errorf("bcrypt password: status = %d, want 200", rec.Code)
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
