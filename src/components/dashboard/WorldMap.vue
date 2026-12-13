<script setup>
import { computed, ref } from "vue";
import { feature } from "topojson-client";
import { geoNaturalEarth1, geoPath } from "d3-geo";
import topology from "world-atlas/countries-50m.json";
import allCountries from "world-countries";
import { flagEmoji } from "@/lib/country.js";

// World map of where mail originates, by source-IP country. Countries that
// sent mail are highlighted (red where any of it failed DMARC, green where
// everything passed); hovering one shows its failed/total counts.
//
// Shapes are Natural Earth countries (world-atlas, 50m so small states such
// as Singapore exist) drawn through d3-geo's Natural Earth projection. That
// projection keeps the continents proportional; a plain longitude/latitude
// grid would stretch the poles and squash everything near the equator.

const props = defineProps({
  countries: {
    type: Array,
    default: () => [],
  },
});

const WIDTH = 1000;
const HEIGHT = 520;

const countryFeatures = feature(topology, topology.objects.countries).features;

// Antarctica (id 010) would eat the bottom eighth of the map and never
// sends mail; fitting to the other countries uses the space for the world
// people actually send from.
const fitTarget = {
  type: "FeatureCollection",
  features: countryFeatures.filter((country) => String(country.id) !== "010"),
};

const projection = geoNaturalEarth1().fitExtent(
  [
    [8, 8],
    [WIDTH - 8, HEIGHT - 8],
  ],
  fitTarget,
);
const path = geoPath(projection);

// The atlas keys shapes by numeric ISO id; the API reports alpha-2 codes.
// world-countries carries both, so it is the bridge between the two.
const alpha2ByNumericId = new Map(
  allCountries.map((country) => [
    String(country.ccn3).padStart(3, "0"),
    country.cca2,
  ]),
);

const shapes = countryFeatures
  .map((country) => ({
    alpha2: alpha2ByNumericId.get(String(country.id).padStart(3, "0")) || "",
    name: country.properties?.name || "",
    d: path(country) || "",
  }))
  .filter((shape) => shape.d);

const byCodeAll = computed(() => {
  const map = new Map();
  for (const stat of props.countries || []) {
    if (stat.country_code) {
      map.set(stat.country_code.toUpperCase(), stat);
    }
  }
  return map;
});

// Country filter: show every country with mail, only those with failed
// mail, or only those whose mail all passed.
const filter = ref("all");
const filters = [
  { id: "all", label: "All" },
  { id: "failed", label: "Has failures" },
  { id: "passing", label: "Passing" },
];

const byCode = computed(() => {
  const map = new Map();
  for (const [code, stat] of byCodeAll.value) {
    if (filter.value === "failed" && !(stat.fail > 0)) continue;
    if (filter.value === "passing" && stat.fail > 0) continue;
    map.set(code, stat);
  }
  return map;
});

const hasAnyCountryData = computed(() => byCodeAll.value.size > 0);
const hasCountryData = computed(() => byCode.value.size > 0);

const maxFail = computed(() =>
  Math.max(0, ...[...byCode.value.values()].map((stat) => stat.fail || 0)),
);

const maxCount = computed(() =>
  Math.max(0, ...[...byCode.value.values()].map((stat) => stat.count || 0)),
);

const totalFail = computed(() =>
  [...byCode.value.values()].reduce((sum, stat) => sum + (stat.fail || 0), 0),
);

const totalMessages = computed(() =>
  [...byCode.value.values()].reduce((sum, stat) => sum + (stat.count || 0), 0),
);

const summaryText = computed(() => {
  const count = byCode.value.size;
  if (filter.value === "failed") {
    return `${count} ${count === 1 ? "country" : "countries"} with failed mail · ${formatNumber(totalFail.value)} failed`;
  }
  if (filter.value === "passing") {
    return `${count} ${count === 1 ? "country" : "countries"} passing · ${formatNumber(totalMessages.value)} messages`;
  }
  return `${count} ${count === 1 ? "country" : "countries"} sending mail · ${formatNumber(totalFail.value)} failed`;
});

const formatNumber = (num) => new Intl.NumberFormat().format(num || 0);

function fillStyle(shape) {
  const stat = byCode.value.get(shape.alpha2);
  if (!stat) return {};
  if (stat.fail > 0) {
    return {
      fill: "var(--c-danger)",
      fillOpacity: (0.3 + 0.6 * (stat.fail / maxFail.value)).toFixed(2),
    };
  }
  const volume = maxCount.value > 0 ? (stat.count || 0) / maxCount.value : 0;
  return {
    fill: "var(--c-success)",
    fillOpacity: (0.3 + 0.45 * volume).toFixed(2),
  };
}

// Hover tooltip: follows the cursor over a highlighted country and reads
// its counts. Only countries with mail carry one.
const tooltip = ref(null);
const mapContainer = ref(null);

function showTooltip(event, shape) {
  const stat = byCode.value.get(shape.alpha2);
  if (!stat) {
    tooltip.value = null;
    return;
  }
  const rect = mapContainer.value?.getBoundingClientRect();
  tooltip.value = {
    stat,
    // Some country databases carry no English names; the API then reports
    // the code as its own name, in which case the atlas shape name reads
    // better.
    name:
      stat.country_name && stat.country_name !== stat.country_code
        ? stat.country_name
        : shape.name || stat.country_name,
    x: rect ? event.clientX - rect.left : 0,
    y: rect ? event.clientY - rect.top : 0,
  };
}

function hideTooltip() {
  tooltip.value = null;
}
</script>

<template>
  <div class="card map-card">
    <div class="map-head">
      <h2 class="section-title">
        <svg
          width="18"
          height="18"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <circle cx="12" cy="12" r="10" />
          <path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20" />
          <path d="M2 12h20" />
        </svg>
        Mail by Country
      </h2>

      <div class="map-filters" role="group" aria-label="Filter countries">
        <button
          v-for="option in filters"
          :key="option.id"
          type="button"
          :class="{ active: filter === option.id }"
          :aria-pressed="filter === option.id"
          @click="filter = option.id"
        >
          {{ option.label }}
        </button>
      </div>
    </div>

    <div ref="mapContainer" class="map-container" @mouseleave="hideTooltip">
      <svg
        class="world-map"
        :viewBox="`0 0 ${WIDTH} ${HEIGHT}`"
        preserveAspectRatio="xMidYMid meet"
        role="img"
        aria-label="World map of mail volume by source country"
      >
        <path
          v-for="(shape, index) in shapes"
          :key="shape.alpha2 || index"
          :d="shape.d"
          class="country-shape"
          :style="fillStyle(shape)"
          @mouseenter="showTooltip($event, shape)"
          @mousemove="showTooltip($event, shape)"
          @mouseleave="hideTooltip"
        >
          <title>{{ shape.name }}</title>
        </path>
      </svg>

      <div
        v-if="tooltip"
        class="map-tooltip"
        :style="{ left: tooltip.x + 'px', top: tooltip.y + 'px' }"
      >
        <div class="tooltip-title">
          <span v-if="flagEmoji(tooltip.stat.country_code)">{{
            flagEmoji(tooltip.stat.country_code)
          }}</span>
          {{ tooltip.name }}
        </div>
        <div class="tooltip-row tooltip-fail">
          <span>Failed mail</span>
          <strong>{{ formatNumber(tooltip.stat.fail) }}</strong>
        </div>
        <div class="tooltip-row">
          <span>Passed</span>
          <strong>{{ formatNumber(tooltip.stat.pass) }}</strong>
        </div>
        <div class="tooltip-row">
          <span>Total</span>
          <strong>{{ formatNumber(tooltip.stat.count) }}</strong>
        </div>
        <div class="tooltip-row">
          <span>Source IPs</span>
          <strong>{{ formatNumber(tooltip.stat.source_ip_count) }}</strong>
        </div>
      </div>
    </div>

    <p v-if="hasCountryData" class="map-summary">
      {{ summaryText }} Hover a highlighted country for its counts.
    </p>
    <p v-else-if="hasAnyCountryData" class="map-summary">
      No countries match this filter.
    </p>
    <p v-else class="map-summary">
      No country data yet. Configure a GeoIP country database on the server
      (geoip.country_db_path / GEOIP_COUNTRY_DB_PATH) to see where mail comes
      from.
    </p>

    <div class="map-legend">
      <span class="legend-item">
        <span class="legend-swatch legend-fail"></span> Has failures
      </span>
      <span class="legend-item">
        <span class="legend-swatch legend-pass"></span> All passing
      </span>
      <span class="legend-item">
        <span class="legend-swatch legend-none"></span> No mail recorded
      </span>
    </div>
  </div>
</template>

<style scoped>
.map-card {
  padding: 20px;
  min-width: 0;
}

.map-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 16px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border-subtle);
}

.map-head .section-title {
  font-size: 1rem;
  font-weight: 600;
  color: var(--text-main);
  margin: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}

.map-filters {
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-app);
}

.map-filters button {
  border: none;
  background: transparent;
  color: var(--text-muted);
  font-family: var(--font-sans);
  font-size: 0.75rem;
  font-weight: 500;
  padding: 4px 10px;
  border-radius: 6px;
  cursor: pointer;
  white-space: nowrap;
  transition:
    background 0.15s,
    color 0.15s;
}

.map-filters button:hover {
  color: var(--text-main);
}

.map-filters button.active {
  background: var(--c-primary);
  color: #fff;
}

.map-container {
  position: relative;
  border-radius: 10px;
  overflow: hidden;
  background: radial-gradient(
    120% 90% at 50% 0%,
    var(--bg-app) 0%,
    var(--bg-card) 70%
  );
}

.world-map {
  display: block;
  width: 100%;
  height: auto;
  min-height: 260px;
}

.country-shape {
  fill: var(--border-subtle);
  stroke: var(--bg-card);
  stroke-width: 0.4;
  vector-effect: non-scaling-stroke;
}

.map-tooltip {
  position: absolute;
  z-index: 5;
  pointer-events: none;
  transform: translate(-50%, calc(-100% - 10px));
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.18);
  padding: 10px 12px;
  min-width: 170px;
  font-size: 0.8125rem;
  color: var(--text-main);
}

.tooltip-title {
  font-weight: 600;
  margin-bottom: 6px;
}

.tooltip-row {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  color: var(--text-muted);
}

.tooltip-row strong {
  color: var(--text-main);
  font-family: var(--font-mono);
  font-weight: 600;
}

.tooltip-fail strong {
  color: var(--c-danger);
}

.map-summary {
  font-size: 0.8125rem;
  color: var(--text-muted);
  margin: 12px 0 0 0;
}

.summary-fail {
  color: var(--c-danger);
  font-weight: 600;
}

.map-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-top: 10px;
  font-size: 0.75rem;
  color: var(--text-muted);
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.legend-swatch {
  width: 12px;
  height: 12px;
  border-radius: 3px;
  border: 1px solid var(--border-subtle);
}

.legend-fail {
  background: var(--c-danger);
}

.legend-pass {
  background: var(--c-success);
}

.legend-none {
  background: var(--border-subtle);
}
</style>
