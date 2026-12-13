<script setup>
import { computed } from "vue";
import { flagEmoji } from "@/lib/country.js";

// Per-domain drill-down: the aggregate, its sending IPs with countries,
// the country breakdown, a volume trend and the latest reports. Opened
// from the domain-grouped report table.

const props = defineProps({
  isOpen: Boolean,
  domain: {
    type: String,
    default: "",
  },
  overview: {
    type: Object,
    default: null,
  },
  loading: {
    type: Boolean,
    default: false,
  },
});

const emit = defineEmits(["close", "view-report"]);

const summary = computed(() => props.overview?.summary ?? null);
const sources = computed(() => props.overview?.sources ?? []);
const countries = computed(() => props.overview?.countries ?? []);
const daily = computed(() => props.overview?.daily ?? []);
const reports = computed(() => props.overview?.reports ?? []);

const maxDaily = computed(() =>
  Math.max(1, ...daily.value.map((day) => day.total || 0)),
);

const formatNumber = (num) => new Intl.NumberFormat().format(num || 0);

const formatDate = (timestamp, withTime = false) => {
  if (!timestamp) return "N/A";
  const date = new Date(timestamp * 1000);
  const options = { month: "short", day: "numeric" };
  if (withTime) {
    options.hour = "2-digit";
    options.minute = "2-digit";
  }
  return new Intl.DateTimeFormat("en-US", options).format(date);
};

const passPercentage = (source) =>
  source.count > 0 ? (source.pass / source.count) * 100 : 0;

const failPercentage = (source) =>
  source.count > 0 ? (source.fail / source.count) * 100 : 0;

const barHeight = (day) =>
  Math.max(2, ((day.total || 0) / maxDaily.value) * 100);

const compliantShare = (day) =>
  day.total > 0 ? (day.compliant / day.total) * 100 : 0;

const STATUS_LABEL = {
  empty: "EMPTY",
  pass: "PASS",
  warn: "WARN",
  fail: "FAIL",
};
</script>

<template>
  <Teleport to="body">
    <div class="drawer-root" :class="{ 'is-open': isOpen }">
      <div class="backdrop" @click="emit('close')"></div>

      <div class="panel" @click.stop>
        <header class="panel-header">
          <div class="panel-heading">
            <h2 class="panel-title font-mono">{{ domain }}</h2>
            <div class="panel-subtitle">
              <span
                v-if="summary?.policy_p"
                class="policy-badge"
                :class="'policy-' + summary.policy_p"
              >
                {{ summary.policy_p }}
              </span>
              <span v-if="summary?.policy_pct && summary.policy_pct < 100">
                {{ summary.policy_pct }}% of mail
              </span>
              <span v-if="summary?.policy_sp">
                · subdomain policy {{ summary.policy_sp }}
              </span>
            </div>
          </div>
          <button
            class="btn-close"
            aria-label="Close domain overview"
            @click="emit('close')"
          >
            <svg
              width="24"
              height="24"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
            >
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </header>

        <div v-if="loading" class="panel-loading">
          <div class="spinner"></div>
          <p>Loading domain overview…</p>
        </div>

        <div v-else-if="summary" class="panel-body">
          <!-- Stat cards -->
          <div class="stat-grid">
            <div class="stat-card">
              <span class="stat-label">Messages</span>
              <span class="stat-value">{{
                formatNumber(summary.total_messages)
              }}</span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Compliance</span>
              <span
                class="stat-value"
                :class="
                  summary.compliance_rate == null
                    ? ''
                    : summary.compliance_rate >= 95
                      ? 'text-success'
                      : summary.compliance_rate >= 80
                        ? 'text-warning'
                        : 'text-danger'
                "
              >
                {{
                  summary.compliance_rate == null
                    ? "—"
                    : summary.compliance_rate.toFixed(1) + "%"
                }}
              </span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Failed</span>
              <span
                class="stat-value"
                :class="summary.failed_messages > 0 ? 'text-danger' : ''"
              >
                {{ formatNumber(summary.failed_messages) }}
              </span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Source IPs</span>
              <span class="stat-value">{{
                formatNumber(summary.source_ip_count)
              }}</span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Reports</span>
              <span class="stat-value">{{
                formatNumber(summary.reports)
              }}</span>
            </div>
          </div>

          <div class="two-col">
            <!-- Sending sources -->
            <section class="sub-card">
              <h3 class="sub-title">Sending IPs</h3>
              <div v-if="sources.length" class="source-list">
                <div
                  v-for="source in sources"
                  :key="source.source_ip"
                  class="source-item"
                >
                  <div class="source-id">
                    <span class="source-ip font-mono">{{
                      source.source_ip
                    }}</span>
                    <span
                      class="source-country"
                      :class="{ unknown: !source.country_code }"
                    >
                      <template v-if="source.country_code">
                        <span v-if="flagEmoji(source.country_code)">{{
                          flagEmoji(source.country_code)
                        }}</span>
                        {{ source.country_name || source.country_code }}
                      </template>
                      <template v-else>Unknown country</template>
                    </span>
                  </div>
                  <div class="source-stats">
                    <div class="source-count">
                      {{ formatNumber(source.count) }} messages
                    </div>
                    <div class="source-bar">
                      <div
                        class="source-bar-pass"
                        :style="{ width: passPercentage(source) + '%' }"
                      ></div>
                      <div
                        class="source-bar-fail"
                        :style="{ width: failPercentage(source) + '%' }"
                      ></div>
                    </div>
                    <div class="source-legend">
                      <span class="legend-pass">{{ source.pass }} pass</span>
                      <span class="legend-fail">{{ source.fail }} fail</span>
                    </div>
                  </div>
                </div>
              </div>
              <p v-else class="empty-note">No sending sources recorded.</p>
            </section>

            <!-- Countries -->
            <section class="sub-card">
              <h3 class="sub-title">Countries</h3>
              <div v-if="countries.length" class="country-list">
                <div
                  v-for="country in countries"
                  :key="country.country_code || 'unknown'"
                  class="country-item"
                >
                  <span class="country-name">
                    <span v-if="flagEmoji(country.country_code)">{{
                      flagEmoji(country.country_code)
                    }}</span>
                    {{ country.country_name }}
                  </span>
                  <span class="country-counts">
                    <span class="country-total">{{
                      formatNumber(country.count)
                    }}</span>
                    <span
                      v-if="country.fail > 0"
                      class="country-fail"
                      :title="`${country.fail} failed messages`"
                    >
                      {{ formatNumber(country.fail) }} fail
                    </span>
                  </span>
                </div>
              </div>
              <p v-else class="empty-note">No country data.</p>
            </section>
          </div>

          <!-- Volume trend -->
          <section class="sub-card">
            <h3 class="sub-title">Volume trend</h3>
            <div v-if="daily.length" class="chart">
              <div
                v-for="day in daily"
                :key="day.day"
                class="chart-col"
                :title="`${formatDate(day.day)}: ${formatNumber(day.total)} messages, ${formatNumber(day.failed)} failed`"
              >
                <div
                  class="chart-bar"
                  :style="{ height: barHeight(day) + '%' }"
                >
                  <div
                    class="chart-bar-fail"
                    :style="{ height: 100 - compliantShare(day) + '%' }"
                  ></div>
                </div>
                <span class="chart-label">{{ formatDate(day.day) }}</span>
              </div>
            </div>
            <p v-else class="empty-note">No volume data yet.</p>
            <div v-if="daily.length" class="chart-legend">
              <span class="legend-item"
                ><span class="swatch swatch-pass"></span>Compliant</span
              >
              <span class="legend-item"
                ><span class="swatch swatch-fail"></span>Failed</span
              >
            </div>
          </section>

          <!-- Recent reports -->
          <section class="sub-card">
            <h3 class="sub-title">Recent reports</h3>
            <div v-if="reports.length" class="report-list">
              <button
                v-for="report in reports"
                :key="report.id"
                type="button"
                class="report-row"
                @click="emit('view-report', report)"
              >
                <span class="report-org">{{ report.org_name }}</span>
                <span class="report-date">{{
                  formatDate(report.date_begin, true)
                }}</span>
                <span class="report-volume font-mono"
                  >{{ formatNumber(report.total_messages) }} msgs</span
                >
                <span class="report-rate font-mono">
                  {{
                    report.compliance_rate == null
                      ? "—"
                      : report.compliance_rate.toFixed(1) + "%"
                  }}
                </span>
                <span class="badge" :class="'status-' + report.status">
                  <span class="dot"></span>
                  {{ STATUS_LABEL[report.status] }}
                </span>
              </button>
            </div>
            <p v-else class="empty-note">No reports for this domain.</p>
          </section>
        </div>

        <div v-else class="panel-empty">
          <p>Select a domain to see its overview.</p>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.drawer-root {
  position: fixed;
  inset: 0;
  z-index: 50;
  pointer-events: none;
  visibility: hidden;
  transition: visibility 0.3s;
}

.drawer-root.is-open {
  pointer-events: auto;
  visibility: visible;
}

.backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.5);
  backdrop-filter: blur(2px);
  opacity: 0;
  transition: opacity 0.3s;
}

.is-open .backdrop {
  opacity: 1;
}

.panel {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 100%;
  max-width: 760px;
  background: var(--bg-card);
  border-left: 1px solid var(--border-subtle);
  box-shadow: -4px 0 24px rgba(0, 0, 0, 0.15);
  transform: translateX(100%);
  transition: transform 0.3s cubic-bezier(0.16, 1, 0.3, 1);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.is-open .panel {
  transform: translateX(0);
}

.panel-header {
  padding: 20px 24px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  background: var(--bg-app);
  flex-shrink: 0;
  gap: 16px;
}

.panel-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  color: var(--text-main);
  overflow-wrap: anywhere;
}

.panel-subtitle {
  color: var(--text-muted);
  font-size: 0.8125rem;
  margin-top: 6px;
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.btn-close {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
  padding: 4px;
  border-radius: 4px;
  transition: background 0.2s;
  flex-shrink: 0;
}

.btn-close:hover {
  background: var(--border-subtle);
  color: var(--text-main);
}

.panel-loading {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 16px;
  color: var(--text-muted);
}

.spinner {
  width: 32px;
  height: 32px;
  border: 3px solid var(--border-subtle);
  border-top-color: var(--c-primary);
  border-radius: 50%;
  animation: spin 1s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

.panel-body {
  padding: 20px 24px 28px;
  overflow-y: auto;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.panel-empty {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text-muted);
}

.stat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
  gap: 10px;
}

.stat-card {
  padding: 12px 14px;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-app);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.stat-label {
  font-size: 0.6875rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-muted);
  font-weight: 600;
}

.stat-value {
  font-size: 1.125rem;
  font-weight: 700;
  color: var(--text-main);
  font-family: var(--font-mono);
}

.two-col {
  display: grid;
  grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr);
  gap: 16px;
}

.sub-card {
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  padding: 14px 16px;
  background: var(--bg-card);
  min-width: 0;
}

.sub-title {
  margin: 0 0 12px;
  font-size: 0.8125rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--text-muted);
}

.source-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 320px;
  overflow-y: auto;
}

.source-item {
  padding: 10px 12px;
  background: var(--bg-app);
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
}

.source-id {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 6px;
}

.source-ip {
  font-weight: 600;
  font-size: 0.8125rem;
  color: var(--text-main);
  overflow-wrap: anywhere;
}

.source-country {
  font-size: 0.75rem;
  color: var(--text-muted);
  white-space: nowrap;
}

.source-country.unknown {
  font-style: italic;
}

.source-count {
  font-size: 0.75rem;
  color: var(--text-muted);
  margin-bottom: 5px;
}

.source-bar {
  height: 6px;
  background: var(--border-subtle);
  border-radius: 3px;
  overflow: hidden;
  display: flex;
  margin-bottom: 5px;
}

.source-bar-pass {
  background: var(--c-success);
}

.source-bar-fail {
  background: var(--c-danger);
}

.source-legend {
  display: flex;
  gap: 12px;
  font-size: 0.6875rem;
}

.legend-pass {
  color: var(--c-success);
}

.legend-fail {
  color: var(--c-danger);
}

.country-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 320px;
  overflow-y: auto;
}

.country-item {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg-app);
  font-size: 0.8125rem;
}

.country-name {
  color: var(--text-main);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.country-counts {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  font-family: var(--font-mono);
}

.country-total {
  color: var(--text-main);
  font-weight: 600;
}

.country-fail {
  color: var(--c-danger);
  font-size: 0.75rem;
}

.chart {
  display: flex;
  align-items: flex-end;
  gap: 4px;
  height: 120px;
  padding-top: 6px;
}

.chart-col {
  flex: 1;
  min-width: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  align-items: stretch;
  gap: 4px;
}

.chart-bar {
  width: 100%;
  min-height: 2px;
  background: var(--c-success);
  border-radius: 3px 3px 0 0;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  overflow: hidden;
}

.chart-bar-fail {
  width: 100%;
  background: var(--c-danger);
}

.chart-label {
  font-size: 0.625rem;
  color: var(--text-muted);
  text-align: center;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.chart-legend {
  display: flex;
  gap: 16px;
  margin-top: 8px;
  font-size: 0.75rem;
  color: var(--text-muted);
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.swatch {
  width: 10px;
  height: 10px;
  border-radius: 2px;
}

.swatch-pass {
  background: var(--c-success);
}

.swatch-fail {
  background: var(--c-danger);
}

.report-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.report-row {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) auto auto auto auto;
  align-items: center;
  gap: 12px;
  width: 100%;
  padding: 9px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-app);
  color: var(--text-main);
  font-family: var(--font-sans);
  font-size: 0.8125rem;
  text-align: left;
  cursor: pointer;
  transition:
    border-color 0.15s,
    background 0.15s;
}

.report-row:hover {
  border-color: var(--c-primary);
  background: var(--bg-card);
}

.report-org {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.report-date,
.report-volume,
.report-rate {
  color: var(--text-muted);
  white-space: nowrap;
}

.report-rate {
  font-weight: 600;
}

.badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 8px;
  border-radius: 99px;
  font-size: 0.6875rem;
  font-weight: 600;
  white-space: nowrap;
}

.dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.status-pass {
  background: var(--c-success-soft);
  color: var(--c-success);
}

.status-warn {
  background: var(--c-warning-soft);
  color: var(--c-warning);
}

.status-fail {
  background: var(--c-danger-soft);
  color: var(--c-danger);
}

.status-empty {
  background: var(--border-subtle);
  color: var(--text-muted);
}

.policy-badge {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 0.6875rem;
  font-weight: 600;
  text-transform: uppercase;
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  color: var(--text-muted);
}

.policy-quarantine {
  background: var(--c-warning-soft);
  color: var(--c-warning);
  border-color: transparent;
}

.policy-reject {
  background: var(--c-danger-soft);
  color: var(--c-danger);
  border-color: transparent;
}

.empty-note {
  margin: 0;
  font-size: 0.8125rem;
  color: var(--text-muted);
  font-style: italic;
}

.text-success {
  color: var(--c-success);
}

.text-warning {
  color: var(--c-warning);
}

.text-danger {
  color: var(--c-danger);
}

.font-mono {
  font-family: var(--font-mono);
}

@media (max-width: 720px) {
  .two-col {
    grid-template-columns: 1fr;
  }

  .report-row {
    grid-template-columns: minmax(0, 1fr) auto;
    row-gap: 4px;
  }

  .report-date,
  .report-rate {
    display: none;
  }
}
</style>
