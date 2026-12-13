package api

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/rs/zerolog"

	"github.com/dmarcguardhq/parse-dmarc/internal/config"
)

func TestOIDCConfigErrors(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.OIDCConfig
	}{
		{"missing issuer", config.OIDCConfig{Enabled: true, ClientID: "parse-dmarc"}},
		{"missing client id", config.OIDCConfig{Enabled: true, Issuer: "https://keycloak.example.com/realms/test"}},
		{"bad issuer url", config.OIDCConfig{Enabled: true, Issuer: "keycloak", ClientID: "parse-dmarc"}},
		{"bad redirect url", config.OIDCConfig{
			Enabled:     true,
			Issuer:      "https://keycloak.example.com/realms/test",
			ClientID:    "parse-dmarc",
			RedirectURL: "not-a-url",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := authTestServer(t, WithOIDC(tc.cfg))
			if err := srv.authConfigError(); err == nil {
				t.Fatal("want a configuration error, got nil")
			}
		})
	}

	valid := authTestServer(t, WithOIDC(config.OIDCConfig{
		Enabled:  true,
		Issuer:   "https://keycloak.example.com/realms/test",
		ClientID: "parse-dmarc",
	}))
	if err := valid.authConfigError(); err != nil {
		t.Fatalf("valid OIDC config rejected: %v", err)
	}
}

// With only SSO configured the login page must offer the provider button,
// keep the local form hidden, and still require a session for the API.
func TestSessionStateAdvertisesSSO(t *testing.T) {
	srv := authTestServer(t, WithOIDC(config.OIDCConfig{
		Enabled:     true,
		Issuer:      "https://keycloak.example.com/realms/test",
		ClientID:    "parse-dmarc",
		ButtonLabel: "Sign in with Insight SSO",
	}))
	if err := srv.authConfigError(); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	srv.handleSession(rec, httptest.NewRequest("GET", "/api/session", nil))
	var state sessionState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Authenticated || !state.AuthRequired {
		t.Fatalf("state = %+v, want a required login", state)
	}
	if !state.SSOEnabled || state.SSOLabel != "Sign in with Insight SSO" {
		t.Fatalf("SSO fields = %+v, want enabled with the custom label", state)
	}
	if state.LocalLoginEnabled {
		t.Fatal("local login must be reported off when no local credentials are set")
	}

	// The local login endpoint refuses, and the API stays closed.
	if rec := doLogin(t, srv, "admin", "whatever"); rec.Code != http.StatusForbidden {
		t.Errorf("local login with SSO only: status = %d, want 403", rec.Code)
	}
	if rec := authRequest(srv.authMiddleware(okHandler()), "GET", "/api/statistics", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("API without session: status = %d, want 401", rec.Code)
	}
}

// Sessions created by SSO are not tied to the local username; the middleware
// must accept any session token the store minted.
func TestOIDCSessionAccepted(t *testing.T) {
	srv := authTestServer(t, WithOIDC(config.OIDCConfig{
		Enabled:  true,
		Issuer:   "https://keycloak.example.com/realms/test",
		ClientID: "parse-dmarc",
	}))
	token, err := srv.sessions.create("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/statistics", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rec := httptest.NewRecorder()
	srv.authMiddleware(okHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("SSO session: status = %d, want 200", rec.Code)
	}

	sessionRec := httptest.NewRecorder()
	sessionReq := httptest.NewRequest("GET", "/api/session", nil)
	sessionReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	srv.handleSession(sessionRec, sessionReq)
	var state sessionState
	if err := json.Unmarshal(sessionRec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Authenticated || state.Username != "alice@example.com" {
		t.Fatalf("session state = %+v, want alice signed in", state)
	}
}

func TestGroupMatches(t *testing.T) {
	for _, tc := range []struct {
		actual, allowed string
		want            bool
	}{
		{"dmarc-admins", "dmarc-admins", true},
		{"/dmarc-admins", "dmarc-admins", true},
		{"/parent/dmarc-admins", "dmarc-admins", true},
		{"/parent/dmarc-admins", "/dmarc-admins", true},
		{"dmarc-admins", "dmarc-viewers", false},
		{"", "dmarc-admins", false},
	} {
		if got := groupMatches(tc.actual, tc.allowed); got != tc.want {
			t.Errorf("groupMatches(%q, %q) = %v, want %v", tc.actual, tc.allowed, got, tc.want)
		}
	}
}

// fakeOIDCProvider is a minimal Keycloak stand-in: discovery, JWKS and the
// token endpoint, signing ID tokens with a throwaway RSA key.
type fakeOIDCProvider struct {
	server    *httptest.Server
	signerKey *rsa.PrivateKey
	keyID     string
	nonce     string
	username  string
	groups    []string
	expireIn  time.Duration
	failToken bool
}

func newFakeOIDCProvider(t *testing.T) *fakeOIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeOIDCProvider{
		signerKey: key,
		keyID:     "test-key",
		nonce:     "nonce-from-test",
		username:  "alice",
		groups:    []string{"/dmarc-admins"},
		expireIn:  time.Hour,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, map[string]any{
			"issuer":                                provider.server.URL,
			"authorization_endpoint":                provider.server.URL + "/auth",
			"token_endpoint":                        provider.server.URL + "/token",
			"jwks_uri":                              provider.server.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key:       &provider.signerKey.PublicKey,
			KeyID:     provider.keyID,
			Algorithm: string(jose.RS256),
			Use:       "sig",
		}}}
		writeTestJSON(w, set)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if provider.failToken {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		rawIDToken, err := provider.signIDToken()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeTestJSON(w, map[string]any{
			"access_token": "access-token",
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     rawIDToken,
		})
	})
	provider.server = httptest.NewServer(mux)
	t.Cleanup(provider.server.Close)
	return provider
}

func (p *fakeOIDCProvider) signIDToken() (string, error) {
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: p.signerKey, KeyID: p.keyID}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := map[string]any{
		"iss":                p.server.URL,
		"aud":                "parse-dmarc-test",
		"sub":                "subject-123",
		"iat":                now.Unix(),
		"exp":                now.Add(p.expireIn).Unix(),
		"nonce":              p.nonce,
		"preferred_username": p.username,
		"email":              p.username + "@example.com",
		"groups":             p.groups,
	}
	return jwt.Signed(signer).Claims(claims).Serialize()
}

func writeTestJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// oidcTestServer wires the fake provider into a dashboard server.
func oidcTestServer(t *testing.T, provider *fakeOIDCProvider, allowedGroups []string) *Server {
	t.Helper()
	log := zerolog.Nop()
	srv := NewServer(nil, "127.0.0.1", 0, nil, &log, VersionInfo{},
		WithOIDC(config.OIDCConfig{
			Enabled:       true,
			Issuer:        provider.server.URL,
			ClientID:      "parse-dmarc-test",
			Scopes:        "openid profile email",
			UsernameClaim: "preferred_username",
			GroupsClaim:   "groups",
			AllowedGroups: allowedGroups,
			ButtonLabel:   "Sign in with Keycloak",
		}),
	)
	if err := srv.authConfigError(); err != nil {
		t.Fatal(err)
	}
	return srv
}

func startOIDCLogin(t *testing.T, srv *Server) (*url.URL, string, string) {
	t.Helper()
	req := httptest.NewRequest("GET", "http://dmarc.example.com/api/auth/oidc/login", nil)
	rec := httptest.NewRecorder()
	srv.handleOIDCLogin(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("login status = %d, want 302: %s", rec.Code, rec.Body.String())
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	state := location.Query().Get("state")
	nonce := location.Query().Get("nonce")
	if state == "" || nonce == "" {
		t.Fatalf("authorization URL missing state/nonce: %s", location)
	}
	if challenge := location.Query().Get("code_challenge"); challenge == "" {
		t.Fatal("authorization URL missing the PKCE challenge")
	}
	if method := location.Query().Get("code_challenge_method"); method != "S256" {
		t.Fatalf("code_challenge_method = %q, want S256", method)
	}
	return location, state, nonce
}

func TestOIDCLoginFlow(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	srv := oidcTestServer(t, provider, nil)

	authURL, state, nonce := startOIDCLogin(t, srv)
	provider.nonce = nonce
	if got := authURL.Query().Get("redirect_uri"); got != "http://dmarc.example.com/api/auth/oidc/callback" {
		t.Fatalf("redirect_uri = %q, want the callback on the request host", got)
	}

	callback := httptest.NewRequest("GET", "http://dmarc.example.com/api/auth/oidc/callback?code=test-code&state="+url.QueryEscape(state), nil)
	rec := httptest.NewRecorder()
	srv.handleOIDCCallback(rec, callback)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("callback status = %d, want 303: %s", rec.Code, rec.Body.String())
	}
	if location := rec.Header().Get("Location"); location != "/" {
		t.Fatalf("callback redirect = %q, want /", location)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName || cookies[0].Value == "" {
		t.Fatalf("callback must set a session cookie, got %v", cookies)
	}

	// The minted session authenticates API calls and names the SSO user.
	apiReq := httptest.NewRequest("GET", "/api/statistics", nil)
	apiReq.AddCookie(cookies[0])
	apiRec := httptest.NewRecorder()
	srv.authMiddleware(okHandler()).ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusOK {
		t.Fatalf("API with SSO cookie: status = %d, want 200", apiRec.Code)
	}
	sessionReq := httptest.NewRequest("GET", "/api/session", nil)
	sessionReq.AddCookie(cookies[0])
	sessionRec := httptest.NewRecorder()
	srv.handleSession(sessionRec, sessionReq)
	var state2 sessionState
	if err := json.Unmarshal(sessionRec.Body.Bytes(), &state2); err != nil {
		t.Fatal(err)
	}
	if !state2.Authenticated || state2.Username != "alice" {
		t.Fatalf("session = %+v, want alice signed in", state2)
	}
}

func TestOIDCLoginRejectsDisallowedGroup(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	srv := oidcTestServer(t, provider, []string{"/dmarc-viewers"})

	_, state, nonce := startOIDCLogin(t, srv)
	provider.nonce = nonce

	callback := httptest.NewRequest("GET", "http://dmarc.example.com/api/auth/oidc/callback?code=test-code&state="+url.QueryEscape(state), nil)
	rec := httptest.NewRecorder()
	srv.handleOIDCCallback(rec, callback)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if location := rec.Header().Get("Location"); !strings.Contains(location, "sso_error=not_allowed") {
		t.Fatalf("redirect = %q, want sso_error=not_allowed", location)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("refused login must not set a session cookie, got %v", cookies)
	}
}

func TestOIDCLoginRejectsReplayedState(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	srv := oidcTestServer(t, provider, nil)

	_, state, nonce := startOIDCLogin(t, srv)
	provider.nonce = nonce

	callbackURL := "http://dmarc.example.com/api/auth/oidc/callback?code=test-code&state=" + url.QueryEscape(state)
	first := httptest.NewRecorder()
	srv.handleOIDCCallback(first, httptest.NewRequest("GET", callbackURL, nil))
	if first.Code != http.StatusSeeOther {
		t.Fatalf("first callback status = %d", first.Code)
	}

	second := httptest.NewRecorder()
	srv.handleOIDCCallback(second, httptest.NewRequest("GET", callbackURL, nil))
	if location := second.Header().Get("Location"); !strings.Contains(location, "sso_error=invalid_state") {
		t.Fatalf("replayed state redirect = %q, want sso_error=invalid_state", location)
	}
}

// A token endpoint failure must send the browser back to the login page,
// not leak a 500 or a partial session.
func TestOIDCLoginExchangeFailure(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.failToken = true
	srv := oidcTestServer(t, provider, nil)

	_, state, _ := startOIDCLogin(t, srv)
	callback := httptest.NewRequest("GET", "http://dmarc.example.com/api/auth/oidc/callback?code=test-code&state="+url.QueryEscape(state), nil)
	rec := httptest.NewRecorder()
	srv.handleOIDCCallback(rec, callback)
	if location := rec.Header().Get("Location"); !strings.Contains(location, "sso_error=exchange_failed") {
		t.Fatalf("redirect = %q, want sso_error=exchange_failed", location)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatal("failed exchange must not set a session cookie")
	}
}
