<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { formatDuration } from '../analysis'
  import { stamp } from '../explore'

  type CovSeg = { start: number; end: number; kind: 'covered' | 'gap' | 'stale' }
  type CovRow = {
    mac: string
    label: string
    focusPct: number
    baselinePct: number
    longestGap: number
    latestAge: number | null
    fresh: boolean
    qualifyingDays: number
    totalDays: number
    segments: CovSeg[]
  }

  let {
    data,
    start,
    end,
    onOpenExplore,
  }: {
    data: {
      recordOnChange?: boolean
      maxIntervalSeconds?: number
      recordIntervalSeconds?: number
      staleSeconds?: number
      rows?: CovRow[]
    }
    start: number
    end: number
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number }) => void
  } = $props()

  let rows = $derived(data.rows ?? [])
  let dur = $derived(Math.max(1, end - start))
  let hoveredSeg = $state<{ label: string; seg: CovSeg } | null>(null)
</script>

<div class="cov-wrap">
  <div class="cov-key">
    <span><i style:background="var(--green)"></i>Covered</span>
    <span><i style:background="var(--grid)"></i>Uncovered gap</span>
    <span><i style:background="var(--danger)"></i>Stale tail</span>
    <span class="mode-badge">
      {data.recordOnChange
        ? `On-change recording (max ${formatDuration(data.maxIntervalSeconds ?? 300)})`
        : `Fixed interval (${data.recordIntervalSeconds ? formatDuration(data.recordIntervalSeconds) : 'every reading'})`}
    </span>
  </div>

  {#if hoveredSeg}
    <div class="cov-tip">
      <strong>{hoveredSeg.label}</strong>: {hoveredSeg.seg.kind} for
      {formatDuration(hoveredSeg.seg.end - hoveredSeg.seg.start)}
      ({stamp(hoveredSeg.seg.start)} – {stamp(hoveredSeg.seg.end)})
    </div>
  {/if}

  <div class="cov-list">
    {#each rows as r}
      <div class="cov-row">
        <div class="cov-head">
          <strong>{r.label}</strong>
          <span>Focus <b>{r.focusPct}%</b></span>
          <span>Baseline <b>{r.baselinePct}%</b></span>
          <span>Longest gap <b>{formatDuration(r.longestGap)}</b></span>
          {#if r.totalDays > 0}<span>Qualifying days <b>{r.qualifyingDays}/{r.totalDays}</b></span>{/if}
          {#if !r.fresh}<span class="stale-pill">Stale</span>{/if}
        </div>
        <div class="cov-track">
          {#each r.segments as seg}
            {@const left = ((seg.start - start) / dur) * 100}
            {@const width = Math.max(0.5, ((seg.end - seg.start) / dur) * 100)}
            <button
              type="button"
              class="cov-seg {seg.kind}"
              style:left={left + '%'}
              style:width={width + '%'}
              aria-label={`${r.label} ${seg.kind}: ${formatDuration(seg.end - seg.start)}`}
              onmouseenter={() => (hoveredSeg = { label: r.label, seg })}
              onfocus={() => (hoveredSeg = { label: r.label, seg })}
              onclick={() =>
                onOpenExplore?.({
                  sensors: [r.mac],
                  start: seg.start,
                  end: Math.max(seg.end, seg.start + 600),
                })}
            ></button>
          {/each}
        </div>
      </div>
    {/each}
  </div>
</div>

<style>
  .cov-wrap {
    display: grid;
    gap: 10px;
  }
  .cov-key {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 14px;
    font-size: 12px;
    color: var(--muted);
    align-items: center;
  }
  .cov-key span {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  .cov-key i {
    width: 10px;
    height: 10px;
    border-radius: 2px;
    display: inline-block;
  }
  .mode-badge {
    margin-left: auto;
    color: var(--accent);
  }
  .cov-tip {
    font-size: 12px;
    color: var(--muted);
    background: var(--bg);
    padding: 6px 10px;
    border-radius: 5px;
    border: 1px solid var(--grid);
  }
  .cov-tip strong {
    color: var(--ink);
  }
  .cov-list {
    display: grid;
    gap: 12px;
  }
  .cov-row {
    display: grid;
    gap: 6px;
  }
  .cov-head {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 12px;
    font-size: 12px;
    color: var(--muted);
    align-items: baseline;
  }
  .cov-head strong {
    color: var(--ink);
    margin-right: auto;
  }
  .cov-head b {
    color: var(--ink);
    font-weight: 560;
  }
  .stale-pill {
    color: var(--danger);
    font-weight: 600;
  }
  .cov-track {
    position: relative;
    height: 14px;
    background: var(--bg);
    border: 1px solid var(--grid);
    border-radius: 4px;
    overflow: hidden;
  }
  .cov-seg {
    position: absolute;
    top: 0;
    bottom: 0;
  }
  .cov-seg.covered {
    background: var(--green);
    opacity: 0.8;
  }
  .cov-seg.gap {
    background: var(--grid);
  }
  .cov-seg.stale {
    background: var(--danger);
    opacity: 0.7;
  }
</style>
