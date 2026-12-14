<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { stamp } from '../explore'
  import { localDate, localTime } from '../data'

  type TimelineItem = {
    mac: string
    sensorLabel: string
    kind: string
    start: number
    end: number
    amount: number
    unit: string
    recoveryMinutes?: number | null
    isSpan: boolean
    description: string
  }

  let {
    data,
    start,
    end,
    mode = 'sensor',
    onModeChange,
    onOpenExplore,
  }: {
    data: { items?: TimelineItem[]; totalEvents?: number }
    start: number
    end: number
    mode?: string
    onModeChange?: (m: string) => void
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number; marker?: number }) => void
  } = $props()

  let kindFilter = $state('')
  let selected = $state<TimelineItem | null>(null)
  let dur = $derived(Math.max(1, end - start))
  let items = $derived((data.items ?? []).filter((it) => !kindFilter || it.kind === kindFilter))

  const colors: Record<string, string> = {
    cooling: 'var(--s3)',
    humidity: 'var(--s0)',
    motion: 'var(--s2)',
    rotation: 'var(--s1)',
    gap: 'var(--s4)',
    excursion: 'var(--danger)',
  }
  const labels: Record<string, string> = {
    cooling: 'Temp drop',
    humidity: 'Humidity spike',
    motion: 'Movement',
    rotation: 'Orientation',
    gap: 'Reporting gap',
    excursion: 'Outside range',
  }

  let lanes = $derived.by(() => {
    const map = new Map<string, TimelineItem[]>()
    for (const it of items) {
      const key = mode === 'kind' ? (labels[it.kind] ?? it.kind) : it.sensorLabel
      const list = map.get(key) ?? []
      list.push(it)
      map.set(key, list)
    }
    return [...map.entries()]
  })

  const xPct = (t: number) => Math.max(0, Math.min(100, ((t - start) / dur) * 100))
</script>

<div class="ev-wrap">
  <div class="ev-bar">
    <div class="ev-modes">
      <button type="button" class:active={mode !== 'kind'} onclick={() => onModeChange?.('sensor')}>
        By sensor
      </button>
      <button type="button" class:active={mode === 'kind'} onclick={() => onModeChange?.('kind')}>
        By type
      </button>
    </div>
    <select aria-label="Filter timeline events" bind:value={kindFilter}>
      <option value="">All types ({data.totalEvents ?? 0})</option>
      {#each Object.entries(labels) as [k, name]}
        <option value={k}>{name}</option>
      {/each}
    </select>
  </div>

  {#if !lanes.length}
    <p class="viz-empty">No events detected in this range.</p>
  {:else}
    <div class="ev-lanes">
      {#each lanes as [laneName, laneItems]}
        <div class="ev-lane">
          <span class="lane-label" title={laneName}>{laneName}</span>
          <div class="lane-track">
            {#each laneItems as it}
              {@const left = xPct(it.start)}
              {@const right = xPct(it.end)}
              {@const width = Math.max(1.2, right - left)}
              {#if it.isSpan && width > 1.5}
                <button
                  type="button"
                  class="ev-span"
                  class:active={selected === it}
                  style:left={left + '%'}
                  style:width={width + '%'}
                  style:--tone={colors[it.kind] ?? 'var(--accent)'}
                  title={`${it.sensorLabel} · ${it.description} (${stamp(it.start)})`}
                  onclick={() => (selected = it)}
                ></button>
              {:else}
                <button
                  type="button"
                  class="ev-mark"
                  class:active={selected === it}
                  style:left={xPct(it.end) + '%'}
                  style:--tone={colors[it.kind] ?? 'var(--accent)'}
                  title={`${it.sensorLabel} · ${it.description} (${stamp(it.end)})`}
                  onclick={() => (selected = it)}
                ></button>
              {/if}
            {/each}
          </div>
        </div>
      {/each}
      <div class="ev-axis">
        <span></span>
        <div class="ev-ticks">
          <span>{dur > 86400 ? localDate(start) : localTime(start)}</span>
          <span>{dur > 86400 ? localDate(start + dur / 2) : localTime(start + dur / 2)}</span>
          <span>{dur > 86400 ? localDate(end) : localTime(end)}</span>
        </div>
      </div>
    </div>
    {#if selected}
      <div class="ev-detail">
        <div>
          <strong>{labels[selected.kind] ?? selected.kind}</strong> · {selected.sensorLabel} — {selected.description}
          <span>
            ({stamp(selected.start)}{selected.end > selected.start ? ` → ${stamp(selected.end)}` : ''})
          </span>
          {#if selected.recoveryMinutes != null}
            <span>· Recovered in {selected.recoveryMinutes} min</span>
          {/if}
        </div>
        <button
          type="button"
          class="link"
          onclick={() =>
            onOpenExplore?.({
              sensors: [selected!.mac],
              start: Math.max(start, selected!.start - 1800),
              end: Math.min(end, selected!.end + 3600),
              marker: selected!.end,
            })}
        >
          Inspect in Explore
        </button>
      </div>
    {/if}
  {/if}
</div>

<style>
  .ev-wrap {
    display: grid;
    gap: 10px;
  }
  .ev-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .ev-bar select {
    min-height: 32px;
    padding: 4px 8px;
    font-size: 12px;
  }
  .ev-modes {
    display: flex;
    gap: 4px;
    background: var(--bg);
    padding: 3px;
    border-radius: 6px;
  }
  .ev-modes button {
    padding: 4px 10px;
    border-radius: 4px;
    font-size: 12px;
    color: var(--muted);
  }
  .ev-modes button.active {
    background: var(--tint);
    color: var(--accent);
  }
  .ev-lanes {
    display: grid;
    gap: 8px;
  }
  .ev-lane,
  .ev-axis {
    display: grid;
    grid-template-columns: 110px minmax(0, 1fr);
    gap: 10px;
    align-items: center;
  }
  .lane-label {
    font-size: 12px;
    color: var(--ink);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .lane-track {
    position: relative;
    height: 26px;
    background: var(--bg);
    border: 1px solid var(--grid);
    border-radius: 5px;
  }
  .ev-span {
    position: absolute;
    top: 4px;
    bottom: 4px;
    background: color-mix(in srgb, var(--tone) 70%, transparent);
    border: 1px solid var(--tone);
    border-radius: 3px;
  }
  .ev-mark {
    position: absolute;
    top: 50%;
    width: 10px;
    height: 10px;
    transform: translate(-50%, -50%) rotate(45deg);
    background: var(--tone);
    border: 1.5px solid var(--paper);
    border-radius: 2px;
  }
  .ev-span.active,
  .ev-mark.active {
    outline: 2px solid var(--ink);
    z-index: 2;
  }
  .ev-ticks {
    display: flex;
    justify-content: space-between;
    font-size: 11px;
    color: var(--muted);
  }
  .ev-detail {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 10px 12px;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: 6px;
    font-size: 12px;
    color: var(--muted);
  }
  .ev-detail strong {
    color: var(--ink);
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
  @media (max-width: 560px) {
    .ev-lane,
    .ev-axis {
      grid-template-columns: 78px minmax(0, 1fr);
    }
  }
</style>
