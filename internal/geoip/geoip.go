// Package geoip resolves a source IP to the country it is registered in.
//
// The answer comes from a local MMDB file (MaxMind GeoLite2-Country, DB-IP
// lite, and similar country-only databases all share the format the reader
// below speaks). Lookup is deliberately a display enrichment only: when no
// database is configured or found, callers get "unknown" and the dashboard
// behaves exactly as it did before countries existed.
package geoip

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/oschwald/geoip2-golang"
)

// Country is one resolved source country. Code is ISO 3166-1 alpha-2
// (for example "US"); Name is its English display name.
type Country struct {
	Code string
	Name string
}

// Resolver resolves source IPs to countries.
type Resolver interface {
	Lookup(ip string) (Country, bool)
}

// DefaultPaths are the locations probed, in order, when no database path is
// configured. They cover a distro package (/usr/share/GeoIP), the systemd
// install this project ships (/var/lib/parse-dmarc, next to the database),
// and a developer's home directory or working directory.
func DefaultPaths() []string {
	paths := []string{
		"/usr/share/GeoIP/GeoLite2-Country.mmdb",
		"/var/lib/parse-dmarc/GeoLite2-Country.mmdb",
		"/var/lib/parse-dmarc/dbip-country-lite.mmdb",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, home+"/.parse-dmarc/GeoLite2-Country.mmdb")
	}
	return append(paths, "./GeoLite2-Country.mmdb", "./dbip-country-lite.mmdb")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Open opens the country database at path when one is given, or probes
// DefaultPaths otherwise. It returns (nil, "", nil) when no database is
// configured or found, so callers can simply run without countries. An
// explicitly configured path that cannot be opened is an error: the
// operator asked for it by name and should hear when it is missing.
func Open(path string) (*MMDBResolver, string, error) {
	if path != "" {
		resolver, err := NewMMDBResolver(path)
		if err != nil {
			return nil, "", fmt.Errorf("open country database %s: %w", path, err)
		}
		return resolver, path, nil
	}
	for _, candidate := range DefaultPaths() {
		if !fileExists(candidate) {
			continue
		}
		resolver, err := NewMMDBResolver(candidate)
		if err != nil {
			// A broken file at a probed location should not stop the
			// dashboard; keep probing, then run without countries.
			continue
		}
		return resolver, candidate, nil
	}
	return nil, "", nil
}

type cacheEntry struct {
	country Country
	ok      bool
}

// MMDBResolver resolves IPs against an MMDB file, caching every answer
// (including misses) so a dashboard page of reports costs one lookup per
// distinct source IP, not one per record.
type MMDBResolver struct {
	reader *geoip2.Reader
	mu     sync.Mutex
	cache  map[string]cacheEntry
}

// NewMMDBResolver opens the MMDB file at path.
func NewMMDBResolver(path string) (*MMDBResolver, error) {
	reader, err := geoip2.Open(path)
	if err != nil {
		return nil, err
	}
	return &MMDBResolver{reader: reader, cache: make(map[string]cacheEntry)}, nil
}

// CountryName picks the display name for a database record: the English
// name when the database has one, else the code itself. Keeping the code
// as the name beats showing a blank next to a country we did identify.
func CountryName(names map[string]string, code string) string {
	if name := names["en"]; name != "" {
		return name
	}
	return code
}

// Lookup resolves one IP. Private, unparseable and unlisted addresses
// simply report "unknown" (ok=false).
func (r *MMDBResolver) Lookup(ip string) (Country, bool) {
	r.mu.Lock()
	if entry, seen := r.cache[ip]; seen {
		r.mu.Unlock()
		return entry.country, entry.ok
	}
	r.mu.Unlock()

	country, ok := r.lookup(ip)

	r.mu.Lock()
	r.cache[ip] = cacheEntry{country: country, ok: ok}
	r.mu.Unlock()
	return country, ok
}

// isoCode returns code upper-cased when it is an ISO 3166-1 alpha-2 code,
// else "". Some country databases answer anycast ranges with a provider
// label instead of a country (the Loyalsoldier Country.mmdb, for example,
// reports "GOOGLE" and "CLOUDFLARE"); showing that as a country would put
// a fake entry on the map and in the list, so it is treated as unknown.
func isoCode(code string) string {
	code = strings.ToUpper(code)
	if len(code) != 2 {
		return ""
	}
	for _, char := range code {
		if char < 'A' || char > 'Z' {
			return ""
		}
	}
	return code
}

// pickCountry extracts the country from a database record, preferring the
// (possibly anycast-adjusted) country and falling back to the registered
// country when that carries no usable ISO code.
func pickCountry(record *geoip2.Country) (Country, bool) {
	if code := isoCode(record.Country.IsoCode); code != "" {
		return Country{Code: code, Name: CountryName(record.Country.Names, code)}, true
	}
	if code := isoCode(record.RegisteredCountry.IsoCode); code != "" {
		return Country{Code: code, Name: CountryName(record.RegisteredCountry.Names, code)}, true
	}
	return Country{}, false
}

func (r *MMDBResolver) lookup(ip string) (Country, bool) {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return Country{}, false
	}
	record, err := r.reader.Country(parsed)
	if err != nil {
		return Country{}, false
	}
	return pickCountry(record)
}

// ErrNoCountryDB is kept for callers that want to distinguish "disabled"
// from a lookup miss without comparing the resolver against nil.
var ErrNoCountryDB = errors.New("no country database configured")

// Close releases the underlying database file.
func (r *MMDBResolver) Close() error {
	if r.reader == nil {
		return nil
	}
	return r.reader.Close()
}
