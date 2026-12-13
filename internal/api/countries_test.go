package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"

	"github.com/dmarcguardhq/parse-dmarc/internal/geoip"
	"github.com/dmarcguardhq/parse-dmarc/internal/parser"
	"github.com/dmarcguardhq/parse-dmarc/internal/storage"
)

type fakeResolver map[string]geoip.Country

func (f fakeResolver) Lookup(ip string) (geoip.Country, bool) {
	country, ok := f[ip]
	return country, ok
}

func testResolver() fakeResolver {
	return fakeResolver{
		"203.0.113.1":  {Code: "US", Name: "United States"},
		"203.0.113.2":  {Code: "US", Name: "United States"},
		"198.51.100.9": {Code: "DE", Name: "Germany"},
	}
}

func TestGroupByCountry(t *testing.T) {
	sources := []storage.TopSourceIP{
		{SourceIP: "203.0.113.1", Count: 10, Pass: 9, Fail: 1},
		{SourceIP: "203.0.113.2", Count: 5, Pass: 5, Fail: 0},
		{SourceIP: "198.51.100.9", Count: 3, Pass: 0, Fail: 3},
		{SourceIP: "192.0.2.44", Count: 2, Pass: 0, Fail: 2},
	}

	groups := groupByCountry(sources, testResolver())

	if len(groups) != 3 {
		t.Fatalf("got %d groups, want 3: %+v", len(groups), groups)
	}
	// Failures first: DE (3 failed), Unknown (2), US (1).
	wantOrder := []string{"DE", "", "US"}
	for i, want := range wantOrder {
		if groups[i].CountryCode != want {
			t.Errorf("groups[%d].CountryCode = %q, want %q (full: %+v)", i, groups[i].CountryCode, want, groups)
		}
	}
	us := groups[2]
	if us.Count != 15 || us.Pass != 14 || us.Fail != 1 || us.SourceIPs != 2 {
		t.Errorf("US aggregate = %+v, want count=15 pass=14 fail=1 source_ip_count=2", us)
	}
	if groups[1].CountryName != "Unknown" {
		t.Errorf("unresolved bucket name = %q, want Unknown", groups[1].CountryName)
	}
}

func TestGroupByCountryWithoutResolver(t *testing.T) {
	sources := []storage.TopSourceIP{
		{SourceIP: "203.0.113.1", Count: 10, Pass: 9, Fail: 1},
		{SourceIP: "198.51.100.9", Count: 3, Pass: 0, Fail: 3},
	}

	groups := groupByCountry(sources, nil)

	if len(groups) != 1 {
		t.Fatalf("got %d groups, want a single Unknown bucket: %+v", len(groups), groups)
	}
	if groups[0].CountryCode != "" || groups[0].Count != 13 || groups[0].Fail != 4 {
		t.Errorf("unknown bucket = %+v, want code=\"\" count=13 fail=4", groups[0])
	}
}

// seedCountryStore stores one report whose records come from the fake
// resolver's IPs plus one unlisted address.
func seedCountryStore(t *testing.T) *storage.Storage {
	t.Helper()
	store, err := storage.NewStorage(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	record := func(ip string, count int, dkim string) parser.Record {
		return parser.Record{
			Row: parser.Row{
				SourceIP:        ip,
				Count:           count,
				PolicyEvaluated: parser.PolicyEvaluated{Disposition: "none", DKIM: dkim, SPF: "fail"},
			},
			Identifiers: parser.Identifiers{HeaderFrom: "example.com"},
		}
	}
	feedback := &parser.Feedback{
		ReportMetadata: parser.ReportMetadata{
			ReportID:  "country-test",
			OrgName:   "tester",
			DateRange: parser.DateRange{Begin: 100, End: 200},
		},
		PolicyPublished: parser.PolicyPublished{Domain: "example.com", P: "none"},
		Records: []parser.Record{
			record("203.0.113.1", 10, "pass"),
			record("198.51.100.9", 3, "fail"),
			record("192.0.2.44", 2, "fail"),
		},
	}
	if err := store.SaveReport(feedback); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestHandleTopSourcesEnrichesCountry(t *testing.T) {
	store := seedCountryStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{}, WithGeoResolver(testResolver()))

	rec := httptest.NewRecorder()
	srv.handleTopSources(rec, httptest.NewRequest("GET", "/api/top-sources", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var sources []storage.TopSourceIP
	if err := json.Unmarshal(rec.Body.Bytes(), &sources); err != nil {
		t.Fatal(err)
	}
	byIP := make(map[string]storage.TopSourceIP)
	for _, s := range sources {
		byIP[s.SourceIP] = s
	}
	if got := byIP["203.0.113.1"]; got.CountryCode != "US" || got.CountryName != "United States" {
		t.Errorf("203.0.113.1 enriched as %+v, want US/United States", got)
	}
	if got := byIP["192.0.2.44"]; got.CountryCode != "" || got.CountryName != "" {
		t.Errorf("unlisted IP enriched as %+v, want empty country", got)
	}
}

func TestHandleReportDetailEnrichesCountry(t *testing.T) {
	store := seedCountryStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{}, WithGeoResolver(testResolver()))

	rec := httptest.NewRecorder()
	srv.handleReportDetail(rec, httptest.NewRequest("GET", "/api/reports/1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var feedback parser.Feedback
	if err := json.Unmarshal(rec.Body.Bytes(), &feedback); err != nil {
		t.Fatal(err)
	}
	byIP := make(map[string]parser.Row)
	for _, record := range feedback.Records {
		byIP[record.Row.SourceIP] = record.Row
	}
	if got := byIP["198.51.100.9"]; got.CountryCode != "DE" || got.CountryName != "Germany" {
		t.Errorf("198.51.100.9 enriched as %+v, want DE/Germany", got)
	}
}

func TestHandleCountries(t *testing.T) {
	store := seedCountryStore(t)
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	srv := NewServer(store, "127.0.0.1", 0, nil, &log, VersionInfo{}, WithGeoResolver(testResolver()))

	rec := httptest.NewRecorder()
	srv.handleCountries(rec, httptest.NewRequest("GET", "/api/countries", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var groups []CountryStat
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil {
		t.Fatal(err)
	}
	byCode := make(map[string]CountryStat)
	for _, g := range groups {
		byCode[g.CountryCode] = g
	}
	if got := byCode["US"]; got.Count != 10 || got.Pass != 10 || got.Fail != 0 {
		t.Errorf("US group = %+v, want count=10 pass=10 fail=0", got)
	}
	if got := byCode["DE"]; got.Fail != 3 {
		t.Errorf("DE group = %+v, want fail=3", got)
	}
	if _, ok := byCode[""]; !ok {
		t.Errorf("want an Unknown group for the unlisted IP, got %+v", groups)
	}
}
