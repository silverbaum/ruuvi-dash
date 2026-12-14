<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  type CompRow = {
    mac: string
    label: string
    focusMean: number | null
    baseMean: number | null
    deltaMean: number | null
    focusMin: number | null
    baseMin: number | null
    focusMax: number | null
    baseMax: number | null
    focusSd: number | null
    baseSd: number | null
    focusCoverage: number
    baseCoverage: number
    focusEventsPerDay: number
    baseEventsPerDay: number
  }

  let {
    data,
    unit,
  }: {
    data: { focusLabel?: string; baselineLabel?: string; rows?: CompRow[] }
    unit: string
  } = $props()

  let rows = $derived(data.rows ?? [])
  const fmt = (v: number | null | undefined, d = 1) => (v == null ? '—' : v.toFixed(d))
  const fmtDelta = (v: number | null | undefined, d = 2) =>
    v == null ? '—' : `${v > 0 ? '+' : ''}${v.toFixed(d)} ${unit}`
</script>

<div class="pc-wrap">
  <div class="pc-head">
    <span><strong>Focus:</strong> {data.focusLabel ?? '—'}</span>
    <span><strong>Baseline:</strong> {data.baselineLabel ?? '—'}</span>
  </div>
  {#if !rows.length}
    <p class="viz-empty">No sensor statistics available for comparison.</p>
  {:else}
    <div class="pc-scroll">
      <table class="pc-table">
        <thead>
          <tr>
            <th>Sensor</th>
            <th>Mean (focus / base)</th>
            <th>Change</th>
            <th>Range (min–max)</th>
            <th>SD</th>
            <th>Events/day</th>
            <th>Coverage</th>
          </tr>
        </thead>
        <tbody>
          {#each rows as r}
            <tr>
              <td><strong>{r.label}</strong></td>
              <td>{fmt(r.focusMean)} / {fmt(r.baseMean)} {unit}</td>
              <td class:pos={(r.deltaMean ?? 0) > 0} class:neg={(r.deltaMean ?? 0) < 0}>
                {fmtDelta(r.deltaMean)}
              </td>
              <td>{fmt(r.focusMin)}–{fmt(r.focusMax)} {unit}</td>
              <td>{fmt(r.focusSd, 2)} / {fmt(r.baseSd, 2)}</td>
              <td>{r.focusEventsPerDay.toFixed(1)} / {r.baseEventsPerDay.toFixed(1)}</td>
              <td>{r.focusCoverage}% / {r.baseCoverage}%</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<style>
  .pc-wrap {
    display: grid;
    gap: 10px;
  }
  .pc-head {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    font-size: 12px;
    color: var(--muted);
  }
  .pc-head strong {
    color: var(--ink);
  }
  .pc-scroll {
    overflow-x: auto;
  }
  .pc-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
    white-space: nowrap;
  }
  .pc-table th,
  .pc-table td {
    text-align: left;
    padding: 8px 10px;
    border-top: 1px solid var(--grid);
  }
  .pc-table th {
    border-top: 0;
    color: var(--muted);
    font-weight: 520;
  }
  .pos {
    color: var(--danger);
    font-weight: 560;
  }
  .neg {
    color: var(--s3);
    font-weight: 560;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
