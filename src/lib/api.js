import ky from "ky";
import { useSettingsStore } from "@/stores";
import log from "@/logger.js";

var requestTimings = new WeakMap();

/**
 * Create a configured ky instance for the current API endpoint.
 *
 * Features:
 * - Automatic JSON parsing
 * - Consistent error handling
 * - Retry logic for transient failures
 * - Configurable timeout
 * - Dynamic API endpoint from settings store
 * - Session cookie (same-origin) so the dashboard login works
 */
function createApiClient() {
  const settingsStore = useSettingsStore();

  return ky.create({
    prefix: settingsStore.apiEndpoint,
    timeout: 30000,
    retry: {
      limit: 3,
      // A 401 is final: retrying only annoys a signed-out user.
      statusCodes: [408, 413, 429, 500, 502, 503, 504],
    },
    credentials: "same-origin",
    hooks: {
      beforeRequest: [
        function logBeforeRequest({ request }) {
          requestTimings.set(request, Date.now());
          log.debug(`API Request: ${request.method} ${request.url}`);
        },
      ],
      afterResponse: [
        function logAfterResponse({ request, response }) {
          var startTime = requestTimings.get(request);
          var duration = startTime ? Date.now() - startTime : 0;
          log.debug(
            `API Response: ${request.method} ${request.url} - ${response.status} ${response.statusText} (${duration}ms)`,
          );
        },
      ],
      beforeError: [
        function logBeforeError({ error }) {
          var { response } = error;
          log.error(
            `API Error: ${response?.status} ${response?.statusText} - ${error.message}`,
          );
          if (response?.status === 401) {
            // The session expired (or was revoked): let the app show the
            // login page instead of a half-empty dashboard.
            window.dispatchEvent(new CustomEvent("pdmarc:unauthorized"));
          }
          if (response?.body) {
            error.message = `API Error: ${response.status} ${response.statusText}`;
          }
          return error;
        },
      ],
    },
  });
}

/**
 * Statistics API
 */
export const getStatistics = () => createApiClient().get("statistics").json();

/**
 * Top sources API
 * @param {number} limit - Maximum number of sources to return
 * @param {string} [domain] - Optional domain scope
 */
export const getTopSources = (limit = 10, domain = "") =>
  createApiClient()
    .get("top-sources", {
      searchParams: domain ? { limit, domain } : { limit },
    })
    .json();

/**
 * Countries API: message totals grouped by the country each source IP
 * is registered in (country_code is "" for the Unknown bucket).
 * @param {string} [domain] - Optional domain scope
 */
export const getCountries = (domain = "") =>
  createApiClient()
    .get("countries", { searchParams: domain ? { domain } : {} })
    .json();

/**
 * Domains API: one aggregate per reporting domain.
 */
export const getDomains = () => createApiClient().get("domains").json();

/**
 * Domain overview: sources, countries, daily trend and recent reports for
 * one domain.
 * @param {string} domain
 */
export const getDomainOverview = (domain) =>
  createApiClient()
    .get(`domains/${encodeURIComponent(domain)}`)
    .json();

/**
 * Reports API
 * @param {Object} options - Query options
 * @param {number} options.limit - Maximum number of reports to return
 * @param {number} options.offset - Offset for pagination
 */
export const getReports = ({ limit = 20, offset = 0 } = {}) =>
  createApiClient().get("reports", { searchParams: { limit, offset } }).json();

/**
 * Get a single report by ID
 * @param {string|number} id - Report ID
 */
export const getReportById = (id) =>
  createApiClient().get(`reports/${id}`).json();

/**
 * Build the server runs: version, commit and build date
 */
export const getVersion = () => createApiClient().get("version").json();

/**
 * Session API: whether the dashboard requires a login and who is signed in.
 * Always answers 200; a signed-out client is a valid state, not an error.
 */
export const getSession = () => createApiClient().get("session").json();

/**
 * Absolute URL that starts the Keycloak/OpenID Connect sign-in flow. The
 * browser navigates to it and the server redirects to the provider.
 */
export function oidcLoginUrl() {
  const settingsStore = useSettingsStore();
  const base = settingsStore.apiEndpoint.replace(/\/+$/, "");
  return `${base}/auth/oidc/login`;
}

/**
 * Sign in with the dashboard credentials.
 * @param {string} username
 * @param {string} password
 */
export const login = (username, password) =>
  createApiClient().post("login", { json: { username, password } }).json();

/**
 * Sign out and clear the session cookie.
 */
export const logout = () => createApiClient().post("logout").json();

export default createApiClient;
