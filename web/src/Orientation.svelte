<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { RotateCcw } from '@lucide/svelte'
  import { age, format, label, type MotionSensor } from './data'
  import { camera, degree, measurement, type Vec } from './orientation'
  import TagModel from './TagModel.svelte'

  let {
    sensors,
    now,
    stale,
    historical = false,
  }: { sensors: MotionSensor[]; now: number; stale: number; historical?: boolean } = $props()
  let selected = $state('')
  let sensor = $derived(sensors.find((s) => s.mac === selected) ?? sensors[0])
  let p = $derived(sensor.latest!)
  let reading = $derived(measurement(p.accelX, p.accelY, p.accelZ))
  let vector = $state(false)
  let showVector = $derived(vector || !reading?.axes)
  const basis: Vec[] = [
    [1, 0, 0],
    [0, 1, 0],
    [0, 0, 1],
  ]
  const colors = ['var(--s2)', 'var(--s3)', 'var(--s0)']
  const initial = { azimuth: 322, elevation: 30 }
  let view = $state({ ...initial })
  let project = $derived(camera(view.azimuth, view.elevation))
  let drag: { id: number; x: number; y: number } | null = null

  function orbit(dx: number, dy: number) {
    view.azimuth = (((view.azimuth + dx) % 360) + 360) % 360
    view.elevation = Math.max(-85, Math.min(85, view.elevation + dy))
  }
  function start(e: PointerEvent & { currentTarget: HTMLElement }) {
    if (!e.isPrimary || e.button !== 0) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY }
  }
  function move(e: PointerEvent) {
    if (!drag || drag.id !== e.pointerId) return
    orbit((drag.x - e.clientX) * 0.55, (e.clientY - drag.y) * 0.55)
    drag.x = e.clientX
    drag.y = e.clientY
  }
  function key(e: KeyboardEvent) {
    switch (e.key) {
      case 'ArrowLeft':
        orbit(-10, 0)
        break
      case 'ArrowRight':
        orbit(10, 0)
        break
      case 'ArrowUp':
        orbit(0, 10)
        break
      case 'ArrowDown':
        orbit(0, -10)
        break
      case 'Home':
        view = { ...initial }
        break
      default:
        return
    }
    e.preventDefault()
  }
</script>

{#snippet arrow(tip: Vec, color: string, offset = 0)}
  {@const length = Math.hypot(tip[0], tip[1])}
  {@const startAt = length * offset}
  <g fill={color} transform={'rotate(' + Math.atan2(tip[1], tip[0]) / degree + ')'}>
    {#if length - startAt > 12}
      <path d={'M' + startAt + ' 0 H' + (length - 8)} stroke={color} stroke-width="3" />
      <path d={'M' + length + ' 0 l-12 -5 v10Z'} />
    {:else}
      <circle cx={startAt} r="5" fill="none" stroke={color} stroke-width="2" />
    {/if}
    <circle cx={startAt} r="3" />
  </g>
{/snippet}

<div class="viewer panel">
  <div class="scene">
    <div class="controls">
      <div class="segments">
        <button
          disabled={!reading?.axes}
          class:selected={!showVector}
          aria-pressed={!showVector}
          onclick={() => (vector = false)}
        >
          Tag tilt
        </button>
        <button class:selected={showVector} aria-pressed={showVector} onclick={() => (vector = true)}>
          Vector
        </button>
      </div>
      <button
        class="icon"
        aria-label="Reset camera"
        title="Reset camera"
        onclick={() => (view = { ...initial })}
      >
        <RotateCcw size={17} />
      </button>
    </div>
    {#if reading}
      {@const floor = project([0, 0, showVector ? 0 : -84])}
      <div
        class="orbit"
        role="slider"
        tabindex="0"
        aria-label="Rotate 3D view"
        aria-valuemin="0"
        aria-valuemax="360"
        aria-valuenow={Math.round(view.azimuth)}
        aria-valuetext={Math.round(view.azimuth) +
          '° azimuth, ' +
          Math.round(view.elevation) +
          '° elevation'}
        onpointerdown={start}
        onpointermove={move}
        onlostpointercapture={() => (drag = null)}
        onkeydown={key}
      >
        <svg viewBox="-156 -150 312 300" aria-hidden="true">
          <g
            transform={'translate(0 ' +
              floor[1] +
              ') scale(1 ' +
              Math.sin(view.elevation * degree) +
              ') rotate(' +
              view.azimuth +
              ')'}
            fill="none"
            stroke="var(--line)"
          >
            {#each [40, 80, 120] as radius}
              <circle r={radius} vector-effect="non-scaling-stroke" />
            {/each}
            <circle
              r="114"
              stroke="var(--faint)"
              stroke-dasharray="1 6.46"
              stroke-width="6"
              opacity=".7"
            />
            <path
              d="M-120 0H120 M0 -120V120"
              stroke-dasharray="3 4"
              vector-effect="non-scaling-stroke"
            />
          </g>
          {#if !showVector && reading.axes}
            {@const normal = project(reading.axes.z)}
            {@const tip = project(reading.axes.z, 117)}
            <path
              d={'M0 ' + floor[1] + ' V' + project([0, 0, 125])[1]}
              stroke="var(--muted)"
              stroke-dasharray="3 5"
            />
            {#if normal[2] < 0}{@render arrow(tip, colors[2], 22 / 117)}{/if}
            <TagModel {normal} x={project(reading.axes.x)} y={project(reading.axes.y)} />
            {#if normal[2] >= 0}{@render arrow(tip, colors[2], 22 / 117)}{/if}
            {#if Math.hypot(tip[0], tip[1]) > 76}
              <text x={tip[0] * 1.17} y={tip[1] * 1.17} fill={colors[2]}>+Z</text>
            {/if}
          {:else}
            {@const unit = 100 / Math.max(1, reading.magnitude)}
            {@const [x, y, z] = reading.vector}
            {@const tip = project([x, y, z], unit)}
            {#each basis as axis, i}
              {@const end = project(axis, 119)}
              <line
                x1={-end[0]}
                y1={-end[1]}
                x2="0"
                y2="0"
                stroke={colors[i]}
                opacity=".4"
                stroke-dasharray="3 4"
              />
              <line x1="0" y1="0" x2={end[0]} y2={end[1]} stroke={colors[i]} stroke-width="1.5" />
              <text x={end[0] * 1.13} y={end[1] * 1.13} fill={colors[i]}>{'XYZ'[i]}</text>
            {/each}
            {@const base = project([x, y, 0], unit)}
            {#each [[x, 0, 0], [0, y, 0]] as side}
              {@const end = project([side[0], side[1], 0], unit)}
              <line
                x1={end[0]}
                y1={end[1]}
                x2={base[0]}
                y2={base[1]}
                stroke="var(--muted)"
                stroke-dasharray="3 4"
              />
            {/each}
            <line
              x1={base[0]}
              y1={base[1]}
              x2={tip[0]}
              y2={tip[1]}
              stroke="var(--muted)"
              stroke-dasharray="3 4"
            />
            {#if reading.magnitude > 0}
              {@render arrow(tip, 'var(--accent)')}
            {:else}
              <circle r="4" fill="var(--accent)" />
            {/if}
          {/if}
        </svg>
      </div>
      <p class="hint">Drag or use arrow keys to rotate</p>
    {:else}
      <p class="empty">All three axes are needed for a 3D view.</p>
    {/if}
  </div>
  <div class="details">
    {#if historical}
      <h3>{label(sensor)}</h3>
      <p>{new Date(p.time * 1000).toLocaleString()}</p>
    {:else}
      <select
        aria-label="3D sensor"
        value={sensor.mac}
        onchange={(e) => (selected = e.currentTarget.value)}
      >
        {#each sensors as item (item.mac)}
          <option value={item.mac}>{label(item)}</option>
        {/each}
      </select>
      <p class:late={now - p.time > stale}>{now - p.time > stale ? 'Stale · ' : ''}{age(p.time, now)}</p>
    {/if}
    <div class="numbers">
      <div>
        Estimated tilt<strong>{reading?.tilt == null ? '—' : reading.tilt.toFixed(1) + '°'}</strong>
      </div>
      <div>
        Magnitude<strong>{reading ? format(reading.magnitude, 'acceleration') + ' g' : '—'}</strong>
      </div>
    </div>
    <div class="values">
      {#each [p.accelX, p.accelY, p.accelZ] as value, i}
        <span>
          <b style:color={colors[i]}>{'XYZ'[i]}</b>
          {value == null ? '—' : format(value, 'acceleration') + ' g'}
        </span>
      {/each}
    </div>
    {#if reading}
      <p class="note">
        {#if showVector}
          {#if reading.magnitude > 0}The gold arrow shows acceleration in the tag’s axes, including
            gravity.{:else}A zero vector has no direction.{/if}
          {#if !reading.axes}
            Tilt is unavailable because the magnitude is far from 1 g.{/if}
        {:else}
          Tilt measures the angle between the tag’s +Z axis and vertical when stationary. Motion can
          distort it. Heading is unknown.
        {/if}
      </p>
    {/if}
  </div>
</div>

<style>
  .viewer {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(310px, 38%);
    margin-bottom: 14px;
    overflow: hidden;
  }
  .scene {
    position: relative;
    background: radial-gradient(ellipse at center, var(--raised), var(--rail));
    display: flex;
    flex-direction: column;
    padding: 12px 16px 14px;
    min-width: 0;
  }
  .controls,
  .values,
  .numbers {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .segments button {
    padding-inline: 13px;
  }
  .orbit {
    flex: 1;
    display: grid;
    place-items: center;
    touch-action: none;
    cursor: grab;
    user-select: none;
  }
  .orbit:active {
    cursor: grabbing;
  }
  svg {
    width: 100%;
    height: 285px;
    display: block;
  }
  text {
    text-anchor: middle;
    dominant-baseline: middle;
    font-weight: 650;
    font-size: 13px;
    paint-order: stroke;
    stroke: var(--bg);
    stroke-width: 3px;
  }
  .hint,
  .empty {
    text-align: center;
    font-size: 12px;
  }
  .empty {
    margin: auto;
    padding-block: 80px;
  }
  .details {
    display: flex;
    justify-content: center;
    flex-direction: column;
    min-width: 0;
    padding: clamp(16px, 2.4vw, 36px);
    font-size: 12px;
    color: var(--muted);
  }
  select {
    width: 100%;
    color: var(--ink);
    margin-bottom: 6px;
    text-overflow: ellipsis;
  }
  .late {
    color: var(--danger);
  }
  .numbers {
    justify-content: start;
    gap: 12%;
    margin-block: 22px 14px;
  }
  strong {
    display: block;
    font-size: clamp(20px, 2vw, 28px);
    letter-spacing: -0.04em;
    font-weight: 500;
    color: var(--ink);
  }
  .values {
    color: var(--ink);
    border-block: 1px solid var(--grid);
    padding-block: 12px;
    flex-wrap: wrap;
  }
  b {
    margin-right: 3px;
  }
  .note {
    font-size: 13px;
    line-height: 1.55;
    margin-top: 17px;
  }
  @media (max-width: 780px) {
    .viewer {
      grid-template-columns: minmax(0, 1fr);
    }
    svg {
      height: 240px;
    }
    .scene {
      padding: 8px 12px 12px;
    }
    .numbers {
      margin-block: 12px 8px;
    }
    .note {
      margin-top: 12px;
    }
    .segments button {
      height: 35px;
    }
  }
</style>
