<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Box } from '@lucide/svelte'
  import { age, format, label, localTime, palette, type MotionSensor } from './data'
  import type { Snippet } from 'svelte'
  let {
    sensors,
    now,
    stale,
    playback,
    playing = false,
  }: {
    sensors: MotionSensor[]
    now: number
    stale: number
    playback?: Snippet
    playing?: boolean
  } = $props()

  let open = $state(false)
  const viewerId = $props.id()

  let rows = $derived(
    sensors.flatMap((sensor) => {
      const p = sensor.latest
      if (!p) return []
      const axes = [p.accelX, p.accelY, p.accelZ]
      if (axes.every((value) => value == null)) return []
      return [{ sensor, axes, time: p.time, magnitude: p.acceleration }]
    }),
  )
  let scale = $derived(
    Math.max(1, ...rows.flatMap((row) => row.axes.map((value) => Math.abs(value ?? 0)))),
  )
</script>

{#if rows.length}
  <section class="acceleration" aria-label={playback ? 'Acceleration playback' : 'Acceleration'}>
    <div class="title">
      <div>
        <h2>{playback ? 'Acceleration playback' : 'Acceleration'}</h2>
        <p>
          {playback
            ? 'Recorded samples in g, including gravity'
            : 'Latest readings in g, including gravity'}
        </p>
      </div>
      <button
        class="secondary"
        aria-expanded={open}
        aria-controls={viewerId}
        onclick={() => (open = !open)}
      >
        <Box size={17} />3D view
      </button>
    </div>
    {@render playback?.()}
    <div id={viewerId}>
      {#if open}
        {#await import('./Orientation.svelte')}
          <p role="status">Loading 3D view…</p>
        {:then module}
          <module.default
            historical={!!playback}
            {playing}
            sensors={rows.map((row) => row.sensor)}
            {now}
            {stale}
          />
        {:catch}
          <p role="alert">Couldn’t load the 3D view. Reload the page to try again.</p>
        {/await}
      {/if}
    </div>
    <ul class="panel">
      {#each rows as row (row.sensor.mac)}
        <li style:--series={palette[row.sensor.position % palette.length]}>
          <div class="sensor">
            <strong title={label(row.sensor)}>{label(row.sensor)}</strong>
            <small class:late={now - row.time > stale}>
              {playback ? localTime(row.time) : age(row.time, now)}
            </small>
          </div>
          <div class="total">
            <small>Magnitude</small>
            <b>{row.magnitude == null ? '—' : format(row.magnitude, 'acceleration') + ' g'}</b>
          </div>
          {#each row.axes as value, i}
            <div class="axis">
              <small>{'XYZ'[i]}</small>
              <span>{value == null ? '—' : format(value, 'acceleration')}</span>
              <div class="track" aria-hidden="true">
                {#if value != null}
                  <i
                    style:left={50 + (50 * Math.min(value, 0)) / scale + '%'}
                    style:width={(50 * Math.abs(value)) / scale + '%'}
                  ></i>
                {/if}
              </div>
            </div>
          {/each}
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  section {
    margin-top: 24px;
  }
  .title {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
  }
  .title button {
    white-space: nowrap;
    flex-shrink: 0;
  }
  .title button[aria-expanded='true'] {
    background: var(--tint);
    color: var(--accent);
    border-color: var(--accent);
  }
  p,
  small {
    color: var(--muted);
    font-size: 12px;
  }
  p {
    margin: 4px 0 13px;
  }
  ul {
    padding: 0 20px;
    margin: 0;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 1.5fr) repeat(3, minmax(0, 1fr)) 90px;
    align-items: center;
    gap: clamp(16px, 3vw, 54px);
    padding: 13px 0;
    font-size: 13px;
  }
  li + li {
    border-top: 1px solid var(--grid);
  }
  strong,
  b {
    font-weight: 550;
  }
  strong {
    display: block;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  strong::before {
    content: '';
    display: inline-block;
    background: var(--series);
    width: 8px;
    height: 8px;
    border-radius: 50%;
    margin-right: 9px;
  }
  .sensor small {
    margin-left: 17px;
  }
  .late {
    color: var(--danger);
  }
  .total {
    grid-column: 5;
    grid-row: 1;
    text-align: right;
  }
  b {
    display: block;
    font-size: 15px;
  }
  .axis {
    display: grid;
    grid-template-columns: auto auto;
    justify-content: space-between;
    align-items: baseline;
  }
  .track {
    grid-column: 1/-1;
    position: relative;
    margin: 8px 0 4px;
    height: 4px;
    background: var(--line);
    border-radius: 2px;
  }
  .track::after {
    content: '';
    position: absolute;
    left: 50%;
    top: -3px;
    width: 1px;
    height: 10px;
    background: var(--muted);
  }
  i {
    position: absolute;
    background: var(--series);
    height: 100%;
    border-radius: 2px;
  }
  @media (max-width: 720px) {
    ul {
      padding: 0 14px;
    }
    li {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 8px 16px;
    }
    .sensor {
      grid-column: span 2;
      font-size: 14px;
    }
    .total {
      grid-column: 3;
    }
    .axis,
    small {
      font-size: 12px;
    }
  }
</style>
