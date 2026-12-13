<script setup>
import { ref, computed } from "vue";

const props = defineProps({
  reports: {
    type: Array,
    default: () => [],
  },
  domains: {
    type: Array,
    default: () => [],
  },
});

const emit = defineEmits(["view-details", "view-domain"]);

// Domain grouping is the default: the reports exist to answer "what is
// happening with this domain", and organization rows are one click away.
const groupBy = ref("domain");
// The domain view can be narrowed to domains that have failures or to
// domains whose mail all passed; the failed count on each row toggles this.
const domainFilter = ref("all");
const searchQuery = ref("");

const normalizedQuery = computed(() => searchQuery.value.trim().toLowerCase());

const filteredReports = computed(() => {
  if (!normalizedQuery.value) return props.reports;
  const query = normalizedQuery.value;
  return props.reports.filter(
    (report) =>
      report.org_name?.toLowerCase().includes(query) ||
      report.domain?.toLowerCase().includes(query),
  );
});

const filteredDomains = computed(() => {
  const query = normalizedQuery.value;
  return props.domains.filter((domain) => {
    if (query && !domain.domain?.toLowerCase().includes(query)) {
      return false;
    }
    if (domainFilter.value === "failed") {
      return domain.failed_messages > 0;
    }
    if (domainFilter.value === "passing") {
      return domain.failed_messages === 0;
    }
    return true;
  });
});

const failedDomainCount = computed(
  () => props.domains.filter((domain) => domain.failed_messages > 0).length,
);

function toggleFailedFilter() {
  domainFilter.value = domainFilter.value === "failed" ? "all" : "failed";
}

const searchPlaceholder = computed(() =>
  groupBy.value === "domain" ? "Filter domain…" : "Filter domain or org…",
);

const formatDate = (timestamp) => {
  if (!timestamp) return "N/A";
  const date = new Date(timestamp * 1000);
  return new Intl.DateTimeFormat("en-US", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
};

const formatNumber = (num) => new Intl.NumberFormat().format(num || 0);

// The backend classifies each report (report.status); this only labels it.
const STATUS_LABEL = {
  empty: "EMPTY",
  pass: "PASS",
  warn: "WARN",
  fail: "FAIL",
};
</script>

<template>
  <div class="card table-container">
    <div class="table-toolbar">
      <div class="toolbar-left">
        <h2 class="section-title">Reports</h2>
        <div class="group-toggle" role="group" aria-label="Group reports by">
          <button
            type="button"
            :class="{ active: groupBy === 'domain' }"
            :aria-pressed="groupBy === 'domain'"
            @click="groupBy = 'domain'"
          >
            By domain
          </button>
          <button
            type="button"
            :class="{ active: groupBy === 'organization' }"
            :aria-pressed="groupBy === 'organization'"
            @click="groupBy = 'organization'"
          >
            By organization
          </button>
        </div>

        <div
          v-if="groupBy === 'domain'"
          class="status-filter"
          role="group"
          aria-label="Filter domains by delivery result"
        >
          <button
            type="button"
            :class="{ active: domainFilter === 'all' }"
            :aria-pressed="domainFilter === 'all'"
            @click="domainFilter = 'all'"
          >
            All
          </button>
          <button
            type="button"
            :class="{ active: domainFilter === 'failed' }"
            :aria-pressed="domainFilter === 'failed'"
            @click="domainFilter = 'failed'"
          >
            Has failures
            <span v-if="failedDomainCount" class="filter-count">{{
              failedDomainCount
            }}</span>
          </button>
          <button
            type="button"
            :class="{ active: domainFilter === 'passing' }"
            :aria-pressed="domainFilter === 'passing'"
            @click="domainFilter = 'passing'"
          >
            Passing
          </button>
        </div>
      </div>

      <div class="search-wrapper">
        <svg
          class="search-icon"
          width="16"
          height="16"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
        >
          <circle cx="11" cy="11" r="8" />
          <path d="m21 21-4.3-4.3" />
        </svg>
        <input
          type="text"
          v-model="searchQuery"
          :placeholder="searchPlaceholder"
          class="search-input"
          aria-label="Filter reports"
        />
      </div>
    </div>

    <!-- Domain grouping: one row per domain, click opens its overview -->
    <div v-if="groupBy === 'domain'" class="table-responsive">
      <table class="report-table">
        <thead>
          <tr>
            <th class="col-domain">Domain</th>
            <th class="col-num text-right">Reports</th>
            <th class="col-num text-right">Messages</th>
            <th class="col-rate text-right">Compliance</th>
            <th class="col-num text-right">Failed</th>
            <th class="col-num text-right">Sources</th>
            <th class="col-policy">Policy</th>
            <th class="col-date">Last report</th>
            <th class="col-action"></th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="domain in filteredDomains"
            :key="domain.domain"
            class="clickable-row"
            @click="emit('view-domain', domain.domain)"
          >
            <td class="col-domain">
              <div class="domain-cell">
                <span class="domain-icon">
                  <svg
                    width="15"
                    height="15"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                  >
                    <circle cx="12" cy="12" r="10" />
                    <path d="M2 12h20" />
                    <path
                      d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"
                    />
                  </svg>
                </span>
                <span class="domain-name font-mono">{{ domain.domain }}</span>
              </div>
            </td>
            <td class="col-num text-right font-mono">
              {{ formatNumber(domain.reports) }}
            </td>
            <td class="col-num text-right font-mono">
              {{ formatNumber(domain.total_messages) }}
            </td>
            <td class="col-rate text-right font-mono">
              <span
                :class="
                  domain.compliance_rate == null
                    ? ''
                    : domain.compliance_rate >= 95
                      ? 'rate-good'
                      : domain.compliance_rate >= 80
                        ? 'rate-warn'
                        : 'rate-bad'
                "
              >
                {{
                  domain.compliance_rate == null
                    ? "—"
                    : domain.compliance_rate.toFixed(1) + "%"
                }}
              </span>
            </td>
            <td class="col-num text-right font-mono">
              <button
                v-if="domain.failed_messages > 0"
                type="button"
                class="fail-count"
                :class="{ active: domainFilter === 'failed' }"
                title="Show only domains with failures"
                @click.stop="toggleFailedFilter"
              >
                {{ formatNumber(domain.failed_messages) }}
              </button>
              <span v-else class="text-muted">0</span>
            </td>
            <td class="col-num text-right font-mono text-muted">
              {{ formatNumber(domain.source_ip_count) }}
            </td>
            <td class="col-policy">
              <span
                class="policy-badge"
                :class="'policy-' + (domain.policy_p || 'none')"
              >
                {{ domain.policy_p || "none" }}
              </span>
            </td>
            <td class="col-date text-muted">
              {{ formatDate(domain.last_seen) }}
            </td>
            <td class="col-action">
              <svg
                class="arrow-icon"
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <polyline points="9 18 15 12 9 6" />
              </svg>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Organization grouping: one row per report, as before -->
    <div v-else class="table-responsive">
      <table class="report-table">
        <thead>
          <tr>
            <th class="col-org">Organization</th>
            <th class="col-domain">Domain</th>
            <th class="col-vol text-right">Messages</th>
            <th class="col-rate text-right">Compliance</th>
            <th class="col-policy">Policy</th>
            <th class="col-date">Date Range</th>
            <th class="col-status">Status</th>
            <th class="col-action"></th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="report in filteredReports"
            :key="report.id"
            @click="emit('view-details', report)"
            class="clickable-row"
          >
            <td class="col-org">
              <div class="org-cell">
                <div class="org-icon">
                  <svg
                    width="16"
                    height="16"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                  >
                    <path d="M3 21h18" />
                    <path d="M5 21V7l8-4 8 4v14" />
                    <path d="M17 21v-5a2 2 0 0 0-2-2h-6a2 2 0 0 0-2 2v5" />
                  </svg>
                </div>
                <span class="org-name">{{ report.org_name || "Unknown" }}</span>
              </div>
            </td>

            <td class="col-domain font-mono">
              {{ report.domain }}
            </td>

            <td class="col-vol text-right font-mono">
              {{ report.total_messages?.toLocaleString() || 0 }}
            </td>

            <td class="col-rate text-right font-mono">
              {{
                report.compliance_rate == null
                  ? "—"
                  : report.compliance_rate.toFixed(1) + "%"
              }}
            </td>

            <td class="col-policy">
              <span
                class="policy-badge"
                :class="'policy-' + (report.policy_p || 'none')"
              >
                {{ report.policy_p || "none" }}
              </span>
            </td>

            <td class="col-date text-muted">
              {{ formatDate(report.date_begin) }}
            </td>

            <td class="col-status">
              <span class="badge" :class="'status-' + report.status">
                <span class="dot"></span>
                {{ STATUS_LABEL[report.status] }}
              </span>
            </td>

            <td class="col-action">
              <svg
                class="arrow-icon"
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <polyline points="9 18 15 12 9 6" />
              </svg>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div
      v-if="
        groupBy === 'domain'
          ? filteredDomains.length === 0
          : filteredReports.length === 0
      "
      class="empty-table"
    >
      <svg
        width="48"
        height="48"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="1.5"
      >
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
        <polyline points="14 2 14 8 20 8" />
        <line x1="12" y1="18" x2="12" y2="12" />
        <line x1="9" y1="15" x2="15" y2="15" />
      </svg>
      <p v-if="searchQuery">No results matching "{{ searchQuery }}"</p>
      <p v-else-if="groupBy === 'domain' && domainFilter === 'failed'">
        No domains with failed mail.
      </p>
      <p v-else-if="groupBy === 'domain' && domainFilter === 'passing'">
        No domains with all mail passing.
      </p>
      <p v-else>No data available yet.</p>
    </div>
  </div>
</template>

<style scoped>
.table-container {
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-card);
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.table-toolbar {
  padding: 16px 20px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  border-bottom: 1px solid var(--border-subtle);
  flex-wrap: wrap;
  gap: 12px;
}

.toolbar-left {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

.section-title {
  font-size: 1rem;
  font-weight: 600;
  margin: 0;
  color: var(--text-main);
}

.group-toggle {
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-app);
}

.group-toggle button {
  border: none;
  background: transparent;
  color: var(--text-muted);
  font-family: var(--font-sans);
  font-size: 0.8125rem;
  font-weight: 500;
  padding: 5px 12px;
  border-radius: 6px;
  cursor: pointer;
  transition:
    background 0.15s,
    color 0.15s;
}

.group-toggle button:hover {
  color: var(--text-main);
}

.group-toggle button.active {
  background: var(--c-primary);
  color: #fff;
}

.status-filter {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.status-filter button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-card);
  color: var(--text-muted);
  font-family: var(--font-sans);
  font-size: 0.75rem;
  font-weight: 500;
  padding: 4px 10px;
  border-radius: 99px;
  cursor: pointer;
  transition:
    background 0.15s,
    border-color 0.15s,
    color 0.15s;
}

.status-filter button:hover {
  color: var(--text-main);
  border-color: var(--c-primary);
}

.status-filter button.active {
  background: var(--c-primary-soft, var(--bg-app));
  border-color: var(--c-primary);
  color: var(--c-primary);
}

.filter-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 99px;
  background: var(--c-danger-soft);
  color: var(--c-danger);
  font-size: 0.6875rem;
  font-weight: 700;
}

.fail-count {
  border: none;
  background: transparent;
  padding: 2px 6px;
  border-radius: 5px;
  color: var(--c-danger);
  font-family: var(--font-mono);
  font-size: 0.8125rem;
  font-weight: 700;
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.fail-count:hover,
.fail-count.active {
  background: var(--c-danger-soft);
  text-decoration: none;
}

.search-wrapper {
  position: relative;
  width: 240px;
  max-width: 100%;
}
.search-icon {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--text-muted);
  pointer-events: none;
}
.search-input {
  width: 100%;
  padding: 8px 12px 8px 32px;
  border: 1px solid var(--border-subtle);
  border-radius: 6px;
  font-family: var(--font-sans);
  font-size: 0.875rem;
  background: var(--bg-app);
  color: var(--text-main);
  transition: border-color 0.2s;
}
.search-input::placeholder {
  color: var(--text-muted);
}
.search-input:focus {
  outline: none;
  border-color: var(--c-primary);
}

.table-responsive {
  width: 100%;
  overflow-x: auto;
}

.report-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.875rem;
  white-space: nowrap;
}

th {
  text-align: left;
  padding: 12px 20px;
  background: var(--bg-app);
  color: var(--text-muted);
  font-weight: 600;
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  border-bottom: 1px solid var(--border-subtle);
}

td {
  padding: 14px 20px;
  border-bottom: 1px solid var(--border-subtle);
  color: var(--text-main);
  transition: background 0.15s;
}

.clickable-row {
  cursor: pointer;
}
.clickable-row:hover {
  background-color: var(--bg-app);
}
.clickable-row:hover .arrow-icon {
  transform: translateX(4px);
  color: var(--c-primary);
}
.clickable-row:last-child td {
  border-bottom: none;
}

.org-cell,
.domain-cell {
  display: flex;
  align-items: center;
  gap: 10px;
}

.org-icon,
.domain-icon {
  width: 28px;
  height: 28px;
  background: var(--bg-app);
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text-muted);
  flex-shrink: 0;
}

.domain-icon {
  width: 24px;
  height: 24px;
}

.org-name {
  font-weight: 500;
}

.domain-name {
  font-weight: 600;
}

.font-mono {
  font-family: var(--font-mono);
  font-size: 0.8125rem;
}

.text-muted {
  color: var(--text-muted);
}

.text-right {
  text-align: right;
}

.text-danger {
  color: var(--c-danger);
  font-weight: 600;
}

.rate-good {
  color: var(--c-success);
  font-weight: 600;
}
.rate-warn {
  color: var(--c-warning);
  font-weight: 600;
}
.rate-bad {
  color: var(--c-danger);
  font-weight: 600;
}

.arrow-icon {
  color: var(--border-subtle);
  transition:
    transform 0.2s,
    color 0.2s;
}

.policy-badge {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 0.7rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.02em;
}

.policy-none {
  background: var(--bg-app);
  color: var(--text-muted);
  border: 1px solid var(--border-subtle);
}

.policy-quarantine {
  background: var(--c-warning-soft);
  color: var(--c-warning);
}

.policy-reject {
  background: var(--c-danger-soft);
  color: var(--c-danger);
}

.badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 99px;
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background-color: currentColor;
}

.status-pass {
  background-color: var(--c-success-soft);
  color: var(--c-success);
}

.status-warn {
  background-color: var(--c-warning-soft);
  color: var(--c-warning);
}

.status-fail {
  background-color: var(--c-danger-soft);
  color: var(--c-danger);
}

.status-empty {
  background-color: var(--border-subtle);
  color: var(--text-muted);
}

.empty-table {
  padding: 48px 20px;
  text-align: center;
  color: var(--text-muted);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
}

.empty-table svg {
  opacity: 0.3;
}

.empty-table p {
  margin: 0;
  font-size: 0.875rem;
}

@media (max-width: 768px) {
  .table-toolbar {
    flex-direction: column;
    align-items: stretch;
  }

  .search-wrapper {
    width: 100%;
  }

  th,
  td {
    padding: 12px 16px;
  }
}
</style>
