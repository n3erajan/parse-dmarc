package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/dmarcguardhq/parse-dmarc/internal/config"
)

// Single sign-on through an OpenID Connect provider (Keycloak in practice).
//
// The flow is the standard authorization-code flow with PKCE:
//
//  1. /api/auth/oidc/login mints a state, a nonce and a PKCE verifier, keeps
//     them in memory for ten minutes and redirects to the provider.
//  2. /api/auth/oidc/callback validates the state (single use), exchanges
//     the code, verifies the ID token signature, issuer, audience, expiry
//     and nonce, optionally checks group membership, and only then creates
//     the same session cookie the local login uses.
//
// Local username/password login is independent: an install can run SSO
// only, local only, or both (for example SSO for staff and a local
// break-glass account).

const oidcStateTTL = 10 * time.Minute

type oidcFlowState struct {
	nonce    string
	verifier string
	expires  time.Time
}

type oidcAuth struct {
	cfg        config.OIDCConfig
	log        *zerolog.Logger
	httpClient *http.Client
	clientErr  error

	mu         sync.Mutex
	provider   *oidc.Provider
	verifier   *oidc.IDTokenVerifier
	oauth2Base oauth2.Config
	states     map[string]oidcFlowState
}

func newOIDCAuth(cfg config.OIDCConfig, log *zerolog.Logger) *oidcAuth {
	cfg = cfg.Normalized()
	auth := &oidcAuth{
		cfg:    cfg,
		log:    log,
		states: make(map[string]oidcFlowState),
	}
	client, err := oidcHTTPClient(cfg)
	if err != nil {
		auth.clientErr = err
		return auth
	}
	auth.httpClient = client
	return auth
}

// oidcHTTPClient builds the client used for discovery and the token
// exchange, honouring an internal CA bundle or (last resort) skipping
// verification.
func oidcHTTPClient(cfg config.OIDCConfig) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.TLSCAFile == "" && !cfg.TLSSkipVerify {
		return &http.Client{Timeout: 15 * time.Second, Transport: transport}, nil
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.TLSSkipVerify {
		// Operator opt-in for a provider with a certificate that cannot be
		// verified; documented as the last resort.
		tlsConfig.InsecureSkipVerify = true // #nosec G402
	}
	if cfg.TLSCAFile != "" {
		pem, err := os.ReadFile(cfg.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("read OIDC CA bundle: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("OIDC CA bundle %s contains no certificates", cfg.TLSCAFile)
		}
		tlsConfig.RootCAs = pool
	}
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Timeout: 15 * time.Second, Transport: transport}, nil
}

// ensureProvider performs OIDC discovery once and caches the provider.
func (a *oidcAuth) ensureProvider(ctx context.Context) error {
	if a.clientErr != nil {
		return a.clientErr
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider != nil {
		return nil
	}

	discoveryCtx := oidc.ClientContext(ctx, a.httpClient)
	provider, err := oidc.NewProvider(discoveryCtx, a.cfg.Issuer)
	if err != nil {
		return fmt.Errorf("OIDC discovery at %s: %w", a.cfg.Issuer, err)
	}
	a.provider = provider
	a.verifier = provider.Verifier(&oidc.Config{ClientID: a.cfg.ClientID})
	a.oauth2Base = oauth2.Config{
		ClientID:     a.cfg.ClientID,
		ClientSecret: a.cfg.ClientSecret,
		Endpoint:     provider.Endpoint(),
		Scopes:       strings.Fields(a.cfg.Scopes),
	}
	return nil
}

// oauthConfig returns the provider's OAuth config with the redirect URL
// that applies to this request.
func (a *oidcAuth) oauthConfig(r *http.Request) oauth2.Config {
	cfg := a.oauth2Base
	cfg.RedirectURL = a.redirectURL(r)
	return cfg
}

// redirectURL prefers the configured callback and otherwise derives it from
// the request, respecting a reverse proxy's Host and scheme headers. The
// provider validates the value against its registered redirect URIs, so a
// spoofed Host cannot redirect the code somewhere useful.
func (a *oidcAuth) redirectURL(r *http.Request) string {
	if a.cfg.RedirectURL != "" {
		return a.cfg.RedirectURL
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		if value := strings.TrimSpace(first); value != "" {
			host = value
		}
	}
	return fmt.Sprintf("%s://%s/api/auth/oidc/callback", scheme, host)
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (a *oidcAuth) storeState(state, nonce, verifier string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for key, entry := range a.states {
		if now.After(entry.expires) {
			delete(a.states, key)
		}
	}
	a.states[state] = oidcFlowState{nonce: nonce, verifier: verifier, expires: now.Add(oidcStateTTL)}
}

// consumeState returns a state entry once and forgets it.
func (a *oidcAuth) consumeState(state string) (oidcFlowState, bool) {
	if state == "" {
		return oidcFlowState{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.states[state]
	if !ok {
		return oidcFlowState{}, false
	}
	delete(a.states, state)
	if time.Now().After(entry.expires) {
		return oidcFlowState{}, false
	}
	return entry, true
}

// claimString reads a string claim.
func claimString(claims map[string]any, name string) string {
	if value, ok := claims[name].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

// claimStrings reads a claim that may be a JSON array of strings, a single
// string (comma-separated) or absent.
func claimStrings(claims map[string]any, name string) []string {
	switch value := claims[name].(type) {
	case []any:
		results := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				results = append(results, strings.TrimSpace(text))
			}
		}
		return results
	case []string:
		return value
	case string:
		results := []string{}
		for _, item := range strings.Split(value, ",") {
			if text := strings.TrimSpace(item); text != "" {
				results = append(results, text)
			}
		}
		return results
	default:
		return nil
	}
}

// groupMatches accepts the group as the provider writes it and with leading
// or parent paths stripped, so both "dmarc-admins" and "/dmarc-admins" (or
// Keycloak's full "/parent/dmarc-admins" path when the mapper includes it)
// match the same configuration.
func groupMatches(actual, allowed string) bool {
	actual = strings.Trim(actual, "/")
	allowed = strings.Trim(allowed, "/")
	if actual == "" || allowed == "" {
		return false
	}
	return actual == allowed || strings.HasSuffix(actual, "/"+allowed)
}

func (a *oidcAuth) groupsAllowed(claims map[string]any) bool {
	if len(a.cfg.AllowedGroups) == 0 {
		return true
	}
	groups := claimStrings(claims, a.cfg.GroupsClaim)
	for _, allowed := range a.cfg.AllowedGroups {
		for _, actual := range groups {
			if groupMatches(actual, allowed) {
				return true
			}
		}
	}
	return false
}

// redirectLoginError sends the browser back to the login page with a short
// code the page turns into a human-readable message.
func (s *Server) redirectLoginError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/?sso_error="+url.QueryEscape(code), http.StatusSeeOther)
}

// handleOIDCLogin starts the authorization-code flow.
func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a := s.oidc
	if a == nil {
		http.NotFound(w, r)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := a.ensureProvider(ctx); err != nil {
		s.log.Error().Err(err).Msg("OIDC provider unavailable")
		s.redirectLoginError(w, r, "provider_unreachable")
		return
	}

	state, err := randomToken()
	if err != nil {
		s.redirectLoginError(w, r, "internal_error")
		return
	}
	nonce, err := randomToken()
	if err != nil {
		s.redirectLoginError(w, r, "internal_error")
		return
	}
	verifier := oauth2.GenerateVerifier()
	a.storeState(state, nonce, verifier)

	oauthConfig := a.oauthConfig(r)
	authURL := oauthConfig.AuthCodeURL(
		state,
		oauth2.S256ChallengeOption(verifier),
		oidc.Nonce(nonce),
	)
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleOIDCCallback finishes the flow and creates the dashboard session.
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a := s.oidc
	if a == nil {
		http.NotFound(w, r)
		return
	}

	query := r.URL.Query()
	if providerError := query.Get("error"); providerError != "" {
		s.log.Warn().Str("error", providerError).Str("description", query.Get("error_description")).Msg("OIDC provider returned an error")
		s.redirectLoginError(w, r, "provider_error")
		return
	}

	state, ok := a.consumeState(query.Get("state"))
	if !ok {
		s.log.Warn().Msg("OIDC callback with invalid or expired state")
		s.redirectLoginError(w, r, "invalid_state")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := a.ensureProvider(ctx); err != nil {
		s.log.Error().Err(err).Msg("OIDC provider unavailable during callback")
		s.redirectLoginError(w, r, "provider_unreachable")
		return
	}

	oauthCtx := oidc.ClientContext(ctx, a.httpClient)
	oauthConfig := a.oauthConfig(r)
	token, err := oauthConfig.Exchange(oauthCtx, query.Get("code"), oauth2.VerifierOption(state.verifier))
	if err != nil {
		s.log.Error().Err(err).Msg("OIDC token exchange failed")
		s.redirectLoginError(w, r, "exchange_failed")
		return
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		s.log.Error().Msg("OIDC token response carried no id_token")
		s.redirectLoginError(w, r, "missing_id_token")
		return
	}
	idToken, err := a.verifier.Verify(oauthCtx, rawIDToken)
	if err != nil {
		s.log.Error().Err(err).Msg("OIDC id_token verification failed")
		s.redirectLoginError(w, r, "invalid_token")
		return
	}

	claims := map[string]any{}
	if err := idToken.Claims(&claims); err != nil {
		s.log.Error().Err(err).Msg("OIDC id_token claims could not be read")
		s.redirectLoginError(w, r, "invalid_token")
		return
	}
	if nonce := claimString(claims, "nonce"); nonce != state.nonce {
		s.log.Warn().Msg("OIDC id_token nonce mismatch")
		s.redirectLoginError(w, r, "invalid_token")
		return
	}

	username := claimString(claims, a.cfg.UsernameClaim)
	if username == "" {
		username = claimString(claims, "email")
	}
	if username == "" {
		username = idToken.Subject
	}
	if username == "" {
		s.redirectLoginError(w, r, "missing_claim")
		return
	}

	if !a.groupsAllowed(claims) {
		s.log.Warn().Str("username", username).Strs("allowed_groups", a.cfg.AllowedGroups).Msg("OIDC login refused: no allowed group")
		s.redirectLoginError(w, r, "not_allowed")
		return
	}

	session, err := s.sessions.create(username)
	if err != nil {
		s.log.Error().Err(err).Msg("failed to create dashboard session after OIDC login")
		s.redirectLoginError(w, r, "internal_error")
		return
	}
	setSessionCookie(w, r, session)
	s.log.Info().Str("user", username).Str("issuer", idToken.Issuer).Msg("dashboard SSO login")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
