package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"

	"github.com/dmarcguardhq/parse-dmarc/internal/parser"
	"github.com/dmarcguardhq/parse-dmarc/internal/storage"
)

// seedDomainStore stores reports for two domains, one with a second, older
// report and one failure, so summaries and the drill-down have something to
// distinguish.
func seedDomainStore(t *testing.T) *storage.Storage {
	t.Helper()
	store, err := storage.NewStorage(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	record := func(ip string, count int, dkim, spf string) parser.Record {
		return parser.Record{
			Row: parser.Row{
				SourceIP:        ip,
				Count:           count,
				PolicyEvaluated: parser.PolicyEvaluated{Disposition: "none", DKIM: dkim, SPF: spf},
			},
			Identifiers: parser.Identifiers{HeaderFrom: "example.com"},
		}
	}
	save := func(domain, reportID string, begin int64, policy string, records ...parser.Record) {
		feedback := &parser.Feedback{
			ReportMetadata: parser.ReportMetadata{
				ReportID:  reportID,
				OrgName:   "tester-" + domain,
				DateRange: parser.DateRange{Begin: begin, End: begin + 86400},
			},
			PolicyPublished: parser.PolicyPublished{Domain: domain, P: policy, PCT: 100},
			Records:         records,
		}
		if err := store.SaveReport(feedback); err != nil {
			t.Fatal(err)
		}
	}

	save("example.com", "report-com-1", 1000, "none",
		record("203.0.113.1", 10, "pass", "pass"),
		record("198.51.100.9", 2, "fail", "fail"),
	)
	save("example.com", "report-com-2", 87400, "reject",
		record("203.0.113.1", 5, "pass", "fail"),
	)
	save("example.org", "report-org-1", 5000, "none",
		record("203.0.113.2", 4, "pass", "pass"),
	)
	return store
}

func TestHandleDomains(t *testing.T) {
	store := seedDomainStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{})

	rec := httptest.NewRecorder()
	srv.handleDomains(rec, httptest.NewRequest("GET", "/api/domains", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var domains []storage.DomainSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &domains); err != nil {
		t.Fatal(err)
	}
	if len(domains) != 2 {
		t.Fatalf("got %d domains, want 2: %+v", len(domains), domains)
	}
	// Busiest first: example.com has 17 messages, example.org 4.
	if domains[0].Domain != "example.com" || domains[1].Domain != "example.org" {
		t.Fatalf("domain order = %q, %q; want example.com first", domains[0].Domain, domains[1].Domain)
	}
	com := domains[0]
	if com.TotalMessages != 17 || com.CompliantMessages != 15 || com.FailedMessages != 2 {
		t.Errorf("example.com summary = %+v, want total=17 compliant=15 failed=2", com)
	}
	if com.Reports != 2 || com.SourceIPs != 2 {
		t.Errorf("example.com reports/sources = %d/%d, want 2/2", com.Reports, com.SourceIPs)
	}
	if com.PolicyP != "reject" {
		t.Errorf("example.com latest policy = %q, want reject (the newer report)", com.PolicyP)
	}
	if com.ComplianceRate == nil || *com.ComplianceRate < 88 || *com.ComplianceRate > 89 {
		t.Errorf("example.com compliance = %v, want about 88.2", com.ComplianceRate)
	}
}

func TestHandleDomainDetail(t *testing.T) {
	store := seedDomainStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{}, WithGeoResolver(testResolver()))

	rec := httptest.NewRecorder()
	srv.handleDomainDetail(rec, httptest.NewRequest("GET", "/api/domains/example.com", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var overview domainOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.Summary.Domain != "example.com" {
		t.Errorf("summary domain = %q, want example.com", overview.Summary.Domain)
	}
	// The busiest source of this domain comes first and carries its country.
	if len(overview.Sources) != 2 {
		t.Fatalf("got %d sources, want 2: %+v", len(overview.Sources), overview.Sources)
	}
	first := overview.Sources[0]
	if first.SourceIP != "203.0.113.1" || first.Count != 15 || first.CountryCode != "US" {
		t.Errorf("first source = %+v, want 203.0.113.1 count=15 country=US", first)
	}
	// The other domain's IP must not leak into this overview.
	for _, source := range overview.Sources {
		if source.SourceIP == "203.0.113.2" {
			t.Error("example.org's source IP leaked into example.com's overview")
		}
	}
	if len(overview.Daily) != 2 {
		t.Errorf("got %d daily buckets, want 2 (two report days): %+v", len(overview.Daily), overview.Daily)
	}
	if len(overview.Reports) != 2 {
		t.Errorf("got %d reports, want 2", len(overview.Reports))
	}
	// Failures first: DE has the 2 failed messages, US only passes.
	if len(overview.Countries) != 2 || overview.Countries[0].CountryCode != "DE" || overview.Countries[0].Fail != 2 {
		t.Errorf("countries = %+v, want DE first with 2 failures", overview.Countries)
	}
}

func TestHandleDomainDetailUnknown(t *testing.T) {
	store := seedDomainStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{})

	rec := httptest.NewRecorder()
	srv.handleDomainDetail(rec, httptest.NewRequest("GET", "/api/domains/does-not-exist.test", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestTopSourcesAndCountriesDomainFilter(t *testing.T) {
	store := seedDomainStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{}, WithGeoResolver(testResolver()))

	rec := httptest.NewRecorder()
	srv.handleTopSources(rec, httptest.NewRequest("GET", "/api/top-sources?domain=example.org", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("top-sources status = %d: %s", rec.Code, rec.Body.String())
	}
	var sources []storage.TopSourceIP
	if err := json.Unmarshal(rec.Body.Bytes(), &sources); err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0].SourceIP != "203.0.113.2" {
		t.Fatalf("example.org sources = %+v, want only 203.0.113.2", sources)
	}

	rec = httptest.NewRecorder()
	srv.handleCountries(rec, httptest.NewRequest("GET", "/api/countries?domain=example.org", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("countries status = %d: %s", rec.Code, rec.Body.String())
	}
	var countries []CountryStat
	if err := json.Unmarshal(rec.Body.Bytes(), &countries); err != nil {
		t.Fatal(err)
	}
	if len(countries) != 1 || countries[0].Count != 4 {
		t.Fatalf("example.org countries = %+v, want a single 4-message bucket", countries)
	}
}
