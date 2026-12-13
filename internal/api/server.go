package api

import (
	"context"
	"crypto/subtle"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-json"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"

	"github.com/dmarcguardhq/parse-dmarc/internal/config"
	"github.com/dmarcguardhq/parse-dmarc/internal/geoip"
	"github.com/dmarcguardhq/parse-dmarc/internal/metrics"
	"github.com/dmarcguardhq/parse-dmarc/internal/storage"
)

//go:embed dist
var distFS embed.FS

// VersionInfo is the build the server runs, as main's ldflags set it.
type VersionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// Server represents the API server
type Server struct {
	storage         *storage.Storage
	metrics         *metrics.Metrics
	log             *zerolog.Logger
	addr            string
	version         VersionInfo
	shutdownTimeout time.Duration

	// Dashboard credentials. Empty means local username/password login is
	// off; SSO can still require a login on its own. See authConfigError.
	authUsername     string
	authPassword     string
	authPasswordHash string
	oidcCfg          config.OIDCConfig
	oidc             *oidcAuth
	sessions         *sessionStore
	loginLimiter     *loginLimiter

	// geoResolver enriches source IPs with countries; nil disables it.
	geoResolver geoip.Resolver
}

// DefaultShutdownTimeout bounds how long in-flight requests may finish once
// the server is asked to stop.
const DefaultShutdownTimeout = 10 * time.Second

// Option configures a Server.
type Option func(*Server)

// WithShutdownTimeout bounds how long in-flight requests may finish on
// shutdown before their connections are closed.
func WithShutdownTimeout(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.shutdownTimeout = d
		}
	}
}

// WithAuth enables dashboard authentication. passwordHash is a bcrypt hash;
// when set it takes precedence over the plaintext password. All empty
// disables authentication.
func WithAuth(username, password, passwordHash string) Option {
	return func(s *Server) {
		s.authUsername = username
		s.authPassword = password
		s.authPasswordHash = passwordHash
	}
}

// WithOIDC enables single sign-on through an OpenID Connect provider
// (Keycloak). Disabled config leaves the middleware untouched.
func WithOIDC(cfg config.OIDCConfig) Option {
	return func(s *Server) {
		s.oidcCfg = cfg
	}
}

// WithGeoResolver sets the country resolver used to enrich source IPs in
// top-sources, report details and the countries endpoint.
func WithGeoResolver(resolver geoip.Resolver) Option {
	return func(s *Server) {
		s.geoResolver = resolver
	}
}

// localLoginEnabled reports whether a username and a password (or hash) are
// configured for the built-in login form.
func (s *Server) localLoginEnabled() bool {
	return s.authUsername != "" && (s.authPassword != "" || s.authPasswordHash != "")
}

// ssoEnabled reports whether the OIDC provider is configured.
func (s *Server) ssoEnabled() bool {
	return s.oidcCfg.Enabled
}

func (s *Server) authEnabled() bool {
	return s.localLoginEnabled() || s.ssoEnabled()
}

// authConfigError rejects a half-configured credential pair instead of
// silently serving an open dashboard the operator meant to close, a bcrypt
// hash that does not parse, and an SSO block that cannot work.
func (s *Server) authConfigError() error {
	usernameSet := s.authUsername != ""
	passwordSet := s.authPassword != "" || s.authPasswordHash != ""
	if usernameSet != passwordSet {
		return fmt.Errorf("dashboard authentication needs both a username and a password: set SERVER_AUTH_USERNAME with SERVER_AUTH_PASSWORD or SERVER_AUTH_PASSWORD_HASH")
	}
	if s.authPasswordHash != "" {
		if _, err := bcrypt.Cost([]byte(s.authPasswordHash)); err != nil {
			return fmt.Errorf("SERVER_AUTH_PASSWORD_HASH is not a valid bcrypt hash: %w", err)
		}
	}

	if s.oidcCfg.Enabled {
		if strings.TrimSpace(s.oidcCfg.Issuer) == "" {
			return fmt.Errorf("OIDC_ISSUER is required when OIDC_ENABLED=true")
		}
		issuer, err := url.Parse(s.oidcCfg.Issuer)
		if err != nil || (issuer.Scheme != "http" && issuer.Scheme != "https") || issuer.Host == "" {
			return fmt.Errorf("OIDC_ISSUER must be an absolute http(s) URL, got %q", s.oidcCfg.Issuer)
		}
		if strings.TrimSpace(s.oidcCfg.ClientID) == "" {
			return fmt.Errorf("OIDC_CLIENT_ID is required when OIDC_ENABLED=true")
		}
		if s.oidcCfg.RedirectURL != "" {
			redirect, err := url.Parse(s.oidcCfg.RedirectURL)
			if err != nil || (redirect.Scheme != "http" && redirect.Scheme != "https") || redirect.Host == "" {
				return fmt.Errorf("OIDC_REDIRECT_URL must be an absolute http(s) URL, got %q", s.oidcCfg.RedirectURL)
			}
		}
	}
	return nil
}

// authMiddleware protects the report API and metrics. The SPA shell and its
// assets stay public: the login page must load before anyone is signed in,
// and it contains no report data. Requests carry either a session cookie
// (the browser login) or HTTP Basic credentials (Prometheus scrapes and
// scripts). An unauthenticated API request gets a plain 401 JSON body and
// deliberately no WWW-Authenticate challenge, so browsers show the app's
// own login page instead of a native credential dialog.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authEnabled() {
			next.ServeHTTP(w, r)
			return
		}

		path := r.URL.Path
		if path == "/healthz" || path == "/readyz" ||
			path == "/api/login" || path == "/api/logout" || path == "/api/session" ||
			path == "/api/auth/oidc/login" || path == "/api/auth/oidc/callback" {
			next.ServeHTTP(w, r)
			return
		}

		// Only the API and metrics carry data worth protecting.
		if path != "/metrics" && !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		if _, ok := s.sessions.get(sessionToken(r)); ok {
			next.ServeHTTP(w, r)
			return
		}
		if s.basicAuthOK(r) {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	})
}

// basicAuthOK checks the HTTP Basic credentials some clients still send.
// It only applies when local credentials exist; SSO users authenticate
// through the provider, not with a password stored here.
func (s *Server) basicAuthOK(r *http.Request) bool {
	if !s.localLoginEnabled() {
		return false
	}
	username, password, ok := r.BasicAuth()
	if !ok {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(s.authUsername)) == 1
	var passwordOK bool
	if s.authPasswordHash != "" {
		passwordOK = bcrypt.CompareHashAndPassword([]byte(s.authPasswordHash), []byte(password)) == nil
	} else {
		passwordOK = subtle.ConstantTimeCompare([]byte(password), []byte(s.authPassword)) == 1
	}
	return userOK && passwordOK
}

// credentialsOK checks a submitted username and password pair.
func (s *Server) credentialsOK(username, password string) bool {
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(s.authUsername)) == 1
	var passwordOK bool
	if s.authPasswordHash != "" {
		passwordOK = bcrypt.CompareHashAndPassword([]byte(s.authPasswordHash), []byte(password)) == nil
	} else {
		passwordOK = subtle.ConstantTimeCompare([]byte(password), []byte(s.authPassword)) == 1
	}
	return userOK && passwordOK
}

// NewServer creates a new API server
func NewServer(store *storage.Storage, host string, port int, m *metrics.Metrics, log *zerolog.Logger, version VersionInfo, opts ...Option) *Server {
	s := &Server{
		storage:         store,
		metrics:         m,
		log:             log,
		addr:            fmt.Sprintf("%s:%d", host, port),
		version:         version,
		shutdownTimeout: DefaultShutdownTimeout,
		sessions:        newSessionStore(),
		loginLimiter:    newLoginLimiter(),
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.oidcCfg.Enabled {
		s.oidc = newOIDCAuth(s.oidcCfg, log)
	}
	return s
}

// Start starts the HTTP server
func (s *Server) Start(ctx context.Context) error {
	if err := s.authConfigError(); err != nil {
		return err
	}

	mux := http.NewServeMux()

	// API routes
	mux.HandleFunc("/api/reports", s.handleReports)
	mux.HandleFunc("/api/reports/", s.handleReportDetail)
	mux.HandleFunc("/api/statistics", s.handleStatistics)
	mux.HandleFunc("/api/top-sources", s.handleTopSources)
	mux.HandleFunc("/api/countries", s.handleCountries)
	mux.HandleFunc("/api/domains", s.handleDomains)
	mux.HandleFunc("/api/domains/", s.handleDomainDetail)
	mux.HandleFunc("/api/session", s.handleSession)
	mux.HandleFunc("/api/login", s.handleLogin)
	mux.HandleFunc("/api/logout", s.handleLogout)
	mux.HandleFunc("/api/auth/oidc/login", s.handleOIDCLogin)
	mux.HandleFunc("/api/auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("/api/version", s.handleVersion)
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/readyz", s.handleReadyz)

	// Prometheus metrics endpoint
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics.Handler())
	}

	// Serve frontend
	// Try to serve embedded files, fallback to nothing if not embedded
	distFiles, err := fs.Sub(distFS, "dist")
	if err == nil {
		mux.Handle("/", http.FileServer(http.FS(distFiles)))
	} else {
		// If dist folder is not embedded, serve a simple message
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				w.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(w, `
					<!DOCTYPE html>
					<html>
					<head><title>DMARC Dashboard</title></head>
					<body>
						<h1>DMARC Report Dashboard API</h1>
						<p>API is running. Frontend assets not embedded yet.</p>
						<ul>
							<li><a href="/api/statistics">Statistics</a></li>
							<li><a href="/api/reports">Reports</a></li>
							<li><a href="/api/top-sources">Top Sources</a></li>
							<li><a href="/metrics">Prometheus Metrics</a></li>
						</ul>
					</body>
					</html>
				`)
			} else {
				http.NotFound(w, r)
			}
		})
	}

	// Build handler chain: CORS -> Auth -> Metrics -> Routes. CORS stays
	// outermost so preflight requests are answered without credentials.
	var handler http.Handler = mux
	if s.metrics != nil {
		handler = s.metrics.HTTPMiddleware(handler)
	}
	handler = s.authMiddleware(handler)
	handler = s.corsMiddleware(handler)

	server := newHTTPServer(s.addr, handler)

	s.log.Info().Str("addr", s.addr).Msg("starting server")
	served := make(chan error, 1)
	go func() { served <- server.ListenAndServe() }()

	select {
	case err := <-served:
		if err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("HTTP server listen on %s: %w", s.addr, err)
		}
		return nil
	case <-ctx.Done():
	}

	// Start returns only once in-flight requests are done, so the caller
	// can close the store behind them.
	s.log.Info().Dur("timeout", s.shutdownTimeout).Msg("shutting down server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("HTTP server shutdown: %w", err)
	}
	return nil
}

// Timeouts of the dashboard HTTP server. They mirror the ones the MCP server
// sets in internal/mcp/server.go, so both operator-facing surfaces bound idle
// and slow clients the same way.
const (
	readTimeout    = 15 * time.Second
	writeTimeout   = 15 * time.Second
	idleTimeout    = 60 * time.Second
	maxHeaderBytes = 1 << 20 // 1 MiB
)

// newHTTPServer builds the dashboard server with the same slow-client bounds
// the MCP server applies.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:           addr,
		Handler:        handler,
		ReadTimeout:    readTimeout,
		WriteTimeout:   writeTimeout,
		IdleTimeout:    idleTimeout,
		MaxHeaderBytes: maxHeaderBytes,
	}
}

// corsMiddleware adds CORS headers
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// handleReports returns a list of reports
func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Parse pagination parameters
	limit := 50
	offset := 0

	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
			limit = l
		}
	}
	if limit > storage.MaxReportLimit {
		limit = storage.MaxReportLimit
	}

	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
		}
	}

	reports, err := s.storage.GetReports(limit, offset)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.writeJSON(w, reports)
}

// handleReportDetail returns a single report detail
func (s *Server) handleReportDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract ID from URL
	idStr := r.URL.Path[len("/api/reports/"):]
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid report ID", http.StatusBadRequest)
		return
	}

	report, err := s.storage.GetReportByID(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	for i := range report.Records {
		report.Records[i].Row.CountryCode, report.Records[i].Row.CountryName = s.countryFor(report.Records[i].Row.SourceIP)
	}

	s.writeJSON(w, report)
}

// handleStatistics returns dashboard statistics
func (s *Server) handleStatistics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	stats, err := s.storage.GetStatistics()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.writeJSON(w, stats)
}

// handleTopSources returns top source IPs
func (s *Server) handleTopSources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	limit := sourceLimit(r, 10, 500)
	domain := domainFilter(r)

	sources, err := s.storage.GetTopSourceIPsForDomain(domain, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.enrichTopSources(sources)

	s.writeJSON(w, sources)
}

// CountryStat aggregates every source IP registered in one country.
type CountryStat struct {
	CountryCode string `json:"country_code"`
	CountryName string `json:"country_name"`
	Count       int    `json:"count"`
	Pass        int    `json:"pass"`
	Fail        int    `json:"fail"`
	SourceIPs   int    `json:"source_ip_count"`
}

// groupByCountry folds per-IP totals into per-country totals. IPs with no
// resolved country (private ranges, or no database configured) land in one
// "Unknown" bucket with an empty code, so the map can say so honestly
// instead of guessing. Ordered by failures first, then volume: the map
// exists to show where mail fails.
func groupByCountry(sources []storage.TopSourceIP, resolver geoip.Resolver) []CountryStat {
	byCode := make(map[string]*CountryStat)
	for _, source := range sources {
		code, name := "", "Unknown"
		if resolver != nil {
			if country, ok := resolver.Lookup(source.SourceIP); ok {
				code, name = country.Code, country.Name
			}
		}
		stat, seen := byCode[code]
		if !seen {
			stat = &CountryStat{CountryCode: code, CountryName: name}
			byCode[code] = stat
		}
		stat.Count += source.Count
		stat.Pass += source.Pass
		stat.Fail += source.Fail
		stat.SourceIPs++
	}

	groups := make([]CountryStat, 0, len(byCode))
	for _, stat := range byCode {
		groups = append(groups, *stat)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Fail != groups[j].Fail {
			return groups[i].Fail > groups[j].Fail
		}
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		return groups[i].CountryName < groups[j].CountryName
	})
	return groups
}

// handleCountries returns message totals grouped by source country.
func (s *Server) handleCountries(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sources, err := s.storage.GetSourceIPStatsForDomain(domainFilter(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.writeJSON(w, groupByCountry(sources, s.geoResolver))
}

// countryFor resolves one IP through the configured resolver, if any.
func (s *Server) countryFor(ip string) (code, name string) {
	if s.geoResolver == nil {
		return "", ""
	}
	country, ok := s.geoResolver.Lookup(ip)
	if !ok {
		return "", ""
	}
	return country.Code, country.Name
}

func (s *Server) enrichTopSources(sources []storage.TopSourceIP) {
	for i := range sources {
		sources[i].CountryCode, sources[i].CountryName = s.countryFor(sources[i].SourceIP)
	}
}

// handleVersion returns the build the server runs
func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.writeJSON(w, s.version)
}

// writeJSON writes JSON response
func (s *Server) writeJSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(data); err != nil {
		s.log.Error().Err(err).Msg("failed to encode JSON")
	}
}

// RefreshMetrics updates all Prometheus metrics from current database state
func (s *Server) RefreshMetrics() {
	if s.metrics == nil {
		return
	}

	// Update basic statistics
	stats, err := s.storage.GetStatistics()
	if err != nil {
		s.log.Error().Err(err).Msg("failed to get statistics for metrics")
	} else {
		s.metrics.UpdateStatistics(
			stats.TotalReports,
			stats.TotalMessages,
			stats.CompliantMessages,
			stats.UniqueSourceIPs,
			stats.UniqueDomains,
			stats.ComplianceRate,
		)
	}

	// Update per-domain metrics
	domainStats, err := s.storage.GetDomainStats()
	if err != nil {
		s.log.Error().Err(err).Msg("failed to get domain stats for metrics")
	} else {
		for _, ds := range domainStats {
			s.metrics.UpdateDomainMetrics(ds.Domain, ds.TotalMessages, ds.ComplianceRate)
		}
	}

	// Update per-organization metrics
	orgStats, err := s.storage.GetOrgStats()
	if err != nil {
		s.log.Error().Err(err).Msg("failed to get org stats for metrics")
	} else {
		for _, os := range orgStats {
			s.metrics.UpdateOrgMetrics(os.OrgName, os.Reports)
		}
	}

	// Update disposition metrics
	dispStats, err := s.storage.GetDispositionStats()
	if err != nil {
		s.log.Error().Err(err).Msg("failed to get disposition stats for metrics")
	} else {
		for _, ds := range dispStats {
			s.metrics.UpdateDispositionMetrics(ds.Disposition, ds.Count)
		}
	}

	// Update authentication results
	spfStats, errSpf := s.storage.GetSPFStats()
	dkimStats, errDkim := s.storage.GetDKIMStats()
	if errSpf != nil {
		s.log.Error().Err(errSpf).Msg("failed to get SPF stats for metrics")
	}
	if errDkim != nil {
		s.log.Error().Err(errDkim).Msg("failed to get DKIM stats for metrics")
	}
	if errSpf == nil && errDkim == nil {
		spfResults := make(map[string]int)
		for _, s := range spfStats {
			spfResults[s.Result] = s.Count
		}
		dkimResults := make(map[string]int)
		for _, d := range dkimStats {
			dkimResults[d.Result] = d.Count
		}
		s.metrics.UpdateAuthResults(spfResults, dkimResults)
	}
}

// GetMetrics returns the metrics instance
func (s *Server) GetMetrics() *metrics.Metrics {
	return s.metrics
}
