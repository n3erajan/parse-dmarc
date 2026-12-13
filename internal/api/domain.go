package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dmarcguardhq/parse-dmarc/internal/storage"
)

// domainOverview is the drill-down payload for one domain: the aggregate,
// its busiest sending IPs with countries, the country breakdown, the daily
// volume trend and the latest reports.
type domainOverview struct {
	Summary   storage.DomainSummary   `json:"summary"`
	Sources   []storage.TopSourceIP   `json:"sources"`
	Countries []CountryStat           `json:"countries"`
	Daily     []storage.DailyStat     `json:"daily"`
	Reports   []storage.ReportSummary `json:"reports"`
}

// handleDomains lists every domain the reports cover.
func (s *Server) handleDomains(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	domains, err := s.storage.GetDomainSummaries()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.writeJSON(w, domains)
}

// handleDomainDetail serves the per-domain overview.
func (s *Server) handleDomainDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	raw := strings.TrimPrefix(r.URL.Path, "/api/domains/")
	domain := strings.TrimSpace(raw)
	if domain == "" || strings.Contains(domain, "/") {
		http.Error(w, "Invalid domain", http.StatusBadRequest)
		return
	}

	summary, err := s.storage.GetDomainSummary(domain)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Domain not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	allSources, err := s.storage.GetSourceIPStatsForDomain(domain)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.enrichTopSources(allSources)

	const topSourceLimit = 10
	sources := allSources
	if len(sources) > topSourceLimit {
		sources = sources[:topSourceLimit]
	}
	if sources == nil {
		sources = []storage.TopSourceIP{}
	}

	countries := groupByCountry(allSources, s.geoResolver)

	const reportLimit = 10
	reports, err := s.storage.GetReportsForDomain(domain, reportLimit, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	daily, err := s.storage.GetDomainDaily(domain, 30)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.writeJSON(w, domainOverview{
		Summary:   *summary,
		Sources:   sources,
		Countries: countries,
		Daily:     daily,
		Reports:   reports,
	})
}

// domainFilter reads the optional ?domain= scope shared by the sources and
// countries endpoints; empty means every domain.
func domainFilter(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("domain"))
}

// sourceLimit parses ?limit= with a default and a ceiling.
func sourceLimit(r *http.Request, fallback, max int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	if value > max {
		return max
	}
	return value
}
