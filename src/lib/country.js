/**
 * Helpers for the country enrichment the API attaches to source IPs
 * (country_code / country_name). Shared by the sources list, the report
 * drawer and the world map so the flag rendering stays identical.
 */

/**
 * Flag emoji for an ISO 3166-1 alpha-2 code, e.g. "US" -> "🇺🇸".
 * Returns "" for anything that is not a two-letter code, so callers can
 * simply skip rendering it.
 */
export function flagEmoji(code) {
  if (!code || !/^[A-Za-z]{2}$/.test(code)) return "";
  const upper = code.toUpperCase();
  return String.fromCodePoint(
    ...[...upper].map((char) => 127397 + char.charCodeAt(0)),
  );
}
