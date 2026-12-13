package geoip

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oschwald/geoip2-golang"
)

func TestCountryNamePrefersEnglish(t *testing.T) {
	names := map[string]string{"en": "United States", "de": "Vereinigte Staaten"}
	if got := CountryName(names, "US"); got != "United States" {
		t.Fatalf("CountryName = %q, want the English name", got)
	}
	if got := CountryName(map[string]string{"de": "Deutschland"}, "DE"); got != "DE" {
		t.Fatalf("CountryName without English = %q, want the code as fallback", got)
	}
	if got := CountryName(nil, "DE"); got != "DE" {
		t.Fatalf("CountryName with no names = %q, want the code", got)
	}
}

// An explicitly configured path that does not exist (or is not an MMDB)
// must be a hard error, not a silent "countries off": the operator named
// the file and should hear that it is wrong.
func TestOpenExplicitBadPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.mmdb")
	if _, _, err := Open(missing); err == nil {
		t.Fatal("want an error for a missing explicitly configured database")
	}

	bogus := filepath.Join(t.TempDir(), "bogus.mmdb")
	if err := os.WriteFile(bogus, []byte("this is not an mmdb file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(bogus); err == nil {
		t.Fatal("want an error for a file that is not an MMDB database")
	}
}

func TestPickCountryRejectsProviderLabels(t *testing.T) {
	// Anycast ranges answered with a provider name are not a country:
	// fall back to the registered country, else report unknown.
	record := &geoip2.Country{}
	record.Country.IsoCode = "GOOGLE"
	record.RegisteredCountry.IsoCode = "US"
	record.RegisteredCountry.Names = map[string]string{"en": "United States"}
	if country, ok := pickCountry(record); !ok || country.Code != "US" || country.Name != "United States" {
		t.Fatalf("provider label with registered country: got %+v ok=%v, want US/United States", country, ok)
	}

	record.RegisteredCountry.IsoCode = ""
	if _, ok := pickCountry(record); ok {
		t.Fatal("provider label with no registered country must resolve as unknown")
	}

	record.Country.IsoCode = "de"
	record.Country.Names = nil
	if country, ok := pickCountry(record); !ok || country.Code != "DE" || country.Name != "DE" {
		t.Fatalf("lowercase ISO code: got %+v ok=%v, want DE with the code as name", country, ok)
	}
}

func TestLookupRejectsUnparseableIP(t *testing.T) {
	resolver := &MMDBResolver{cache: make(map[string]cacheEntry)}
	if _, ok := resolver.Lookup("not-an-ip-address"); ok {
		t.Fatal("an unparseable IP must resolve as unknown, not a country")
	}
}
