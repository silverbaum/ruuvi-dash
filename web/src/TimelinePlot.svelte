<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import {
    format,
    label,
    localTime,
    localDate,
    metricLabels,
    units,
    palette,
    type Metric,
    type Sensor,
    type Schema,
  } from './data'
  import { domain, getTrack, stamp, type Period, type Tracks } from './explore'
  let {
    metric,
    active,
    period,
    reference,
    tracks,
    prior,
    cursor,
    hover,
    inspect,
    pin,
    primary = false,
    selecting = false,
    selection = null,
    onSelectDrag,
  }: {
    metric: Metric
    active: Sensor[]
    period: Period
    reference: Period | null
    tracks: Tracks
    prior: Tracks
    cursor: number | null
    hover: number | null
    inspect: (time: number | null) => void
    pin: (time: number) => void
    primary?: boolean
    selecting?: boolean
    selection?: Period | null
    onSelectDrag?: (start: number, end: number) => void
  } = $props()
  let dragAnchor = $state<number | null>(null)
  let width = $state(700)
  let ticks = $derived(width < 500 ? 3 : 6)
  const duration = (p: Period) => p.end - p.start
  const x = (t: number, p: Period) => (100 * (t - p.start)) / duration(p)
  let bounds = $derived(
    domain(
      active.flatMap((s) =>
        [getTrack(tracks, s)?.stats[metric], getTrack(prior, s)?.stats[metric]].filter(
          (v): v is Schema['Distribution'] => !!v,
        ),
      ),
      metric,
    ),
  )
  const y = (v: number) => (100 * (bounds.max - v)) / (bounds.max - bounds.min)
  const pointer = (e: PointerEvent) => {
    const box = (e.currentTarget as HTMLElement).getBoundingClientRect()
    return Math.round(
      period.start + duration(period) * Math.min(1, Math.max(0, (e.clientX - box.left) / box.width)),
    )
  }
  function line(s: Sensor, data: Tracks, p: Period) {
    const track = getTrack(data, s)
    const points = track?.samples ?? []
    const gaps = track?.events.filter((e) => e.kind === 'gap') ?? []
    let last: number | undefined
    let path = ''
    for (const item of points) {
      const value = item[metric]
      if (value == null) {
        last = undefined
        continue
      }
      const split = last == null || gaps.some((e) => e.time > last! && e.time <= item.time)
      const sx = x(item.time, p).toFixed(3),
        sy = y(value).toFixed(3)
      path += (split ? 'M' : 'L') + sx + ' ' + sy + (split ? 'l0 0' : '')
      last = item.time
    }
    return { path, color: palette[s.position % palette.length], s, points, gaps }
  }
  let lines = $derived(active.map((s) => line(s, tracks, period)))
  let dashed = $derived(reference ? active.map((s) => line(s, prior, reference!)) : [])
  function at(row: ReturnType<typeof line>, time: number, p: Period) {
    if (row.gaps.some((e) => e.start < time && time < e.time)) return '—'
    const pt = row.points.reduce<Schema['Point'] | undefined>(
      (best, v) => (!best || Math.abs(v.time - time) < Math.abs(best.time - time) ? v : best),
      undefined,
    )
    const v = pt?.[metric]
    return v == null || !pt || Math.abs(pt.time - time) > Math.max(1, duration(p) * 0.03)
      ? '—'
      : format(v, metric) + ' ' + units[metric]
  }
  let fraction = $derived(cursor == null ? null : x(cursor, period))
  let refTime = $derived(
    reference && fraction != null ? reference.start + (fraction * duration(reference)) / 100 : null,
  )
  function handleDown(e: PointerEvent) {
    const t = pointer(e)
    if (selecting && onSelectDrag) {
      e.preventDefault()
      ;(e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId)
      dragAnchor = t
      onSelectDrag(t, t)
      return
    }
    pin(t)
  }
  function handleMove(e: PointerEvent) {
    const t = pointer(e)
    if (selecting && dragAnchor != null && onSelectDrag) {
      onSelectDrag(Math.min(dragAnchor, t), Math.max(dragAnchor, t))
      return
    }
    inspect(t)
  }
  function handleUp() {
    dragAnchor = null
  }
  let selLeft = $derived(
    selection ? Math.max(0, Math.min(100, x(Math.min(selection.start, selection.end), period))) : null,
  )
  let selRight = $derived(
    selection ? Math.max(0, Math.min(100, x(Math.max(selection.start, selection.end), period))) : null,
  )
</script>

<div class="lane" class:lead={primary}>
  <div class="readout">
    <strong>{metricLabels[metric]} <small>{units[metric]}</small></strong>
    {#if cursor != null}
      {#each lines as row, i}
        <span title={label(row.s)} style:color={row.color}>
          {at(row, cursor, period)}
          {#if reference && refTime != null && dashed[i]}<em>
              / {at(dashed[i], refTime, reference)}
            </em>{/if}
        </span>
      {/each}
    {/if}
  </div>
  <div
    class:plot={primary}
    class:selecting
    class="surface"
    bind:clientWidth={width}
    role="group"
    aria-label={metricLabels[metric] + ' timeline'}
    onpointermove={handleMove}
    onpointerleave={() => {
      dragAnchor = null
      inspect(null)
    }}
    onpointerdown={handleDown}
    onpointerup={handleUp}
  >
    {#each Array(primary ? 5 : 3) as _, i}
      {@const part = i / (primary ? 4 : 2)}
      <div class="gridline" style:top={100 * part + '%'}>
        <span>{Number(format(bounds.max - (bounds.max - bounds.min) * part, metric))}</span>
      </div>
    {/each}
    {#each Array(ticks + 1) as _, i}
      {@const t = period.start + (duration(period) * i) / ticks}
      <span
        class="time-tick"
        class:first={i === 0}
        class:last={i === ticks}
        style:left={(100 * i) / ticks + '%'}
      >
        {duration(period) > 86400 ? localDate(t) : localTime(t)}
      </span>
    {/each}
    <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" fill="none" aria-hidden="true">
      {#each dashed as row}<path
          class="baseline"
          d={row.path}
          stroke={row.color}
          stroke-dasharray="4 4"
          opacity=".65"
          vector-effect="non-scaling-stroke"
        />{/each}
      {#each lines as row}<path
          d={row.path}
          stroke={row.color}
          stroke-width={primary ? 2 : 1.55}
          stroke-linecap="round"
          stroke-linejoin="round"
          vector-effect="non-scaling-stroke"
        />{/each}
    </svg>
    {#if selLeft != null && selRight != null && selRight > selLeft}
      <div
        class="range-shade"
        style:left={selLeft + '%'}
        style:width={selRight - selLeft + '%'}
        aria-hidden="true"
      ></div>
    {/if}
    {#if !lines.some((r) => r.path) && !dashed.some((r) => r.path)}<span class="none">
        No readings in this range
      </span>{/if}
    {#if fraction != null && cursor != null}
      <div class="cursor" style:left={fraction + '%'}></div>
      {#if primary && hover != null}
        <div class="tooltip" class:flip={fraction > 50} style:left={fraction + '%'}>
          <strong>{stamp(cursor)}</strong>
          {#each lines as row}<div>
              <i style:background={row.color}></i>{label(row.s)} <b>{at(row, cursor, period)}</b>
            </div>{/each}
          {#if refTime != null}<div>Dashed · {stamp(refTime)}</div>{/if}
        </div>
      {/if}
    {/if}
  </div>
</div>

<style>
  .lane {
    padding: 10px 0 4px;
    border-top: 1px solid var(--grid);
  }
  .readout {
    display: flex;
    align-items: baseline;
    gap: 6px 13px;
    overflow-x: auto;
    white-space: nowrap;
    min-height: 23px;
    font-size: 12px;
  }
  .readout strong {
    font-size: 13px;
    font-weight: 550;
    margin-right: auto;
  }
  small,
  em {
    font-style: normal;
    color: var(--muted);
  }
  small {
    font-size: 12px;
    font-weight: 420;
  }
  .surface {
    position: relative;
    margin: 12px 16px 31px 52px;
    font-size: 11px;
    color: var(--muted);
    height: 68px;
    cursor: crosshair;
    touch-action: pan-y;
  }
  .surface.plot {
    height: 150px;
  }
  .surface.selecting {
    cursor: col-resize;
    touch-action: none;
  }
  .range-shade {
    position: absolute;
    top: 0;
    bottom: 0;
    background: color-mix(in srgb, var(--accent) 20%, transparent);
    border-inline: 1.5px solid var(--accent);
    pointer-events: none;
  }
  .time-tick {
    top: calc(100% + 7px);
  }
  .none {
    display: block;
    text-align: center;
    position: absolute;
    inset: 30% 0;
  }
  .cursor {
    background: var(--accent);
  }
  .tooltip {
    font-size: 12px;
  }
  @media (max-width: 720px) {
    .surface {
      font-size: 10px;
      margin-left: 44px;
      margin-right: 10px;
    }
    .surface.plot {
      height: 116px;
    }
  }
</style>
