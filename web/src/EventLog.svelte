<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { ThermometerSnowflake, Droplets, Move3d, Rotate3d, Unplug } from '@lucide/svelte'
  import { describe, eventColors, eventLabels, stamp, type Incident } from './explore'
  import { label } from './data'
  let {
    events,
    filter = $bindable(),
    selected,
    choose,
    omitted,
    gap,
  }: {
    events: Incident[]
    filter: string
    selected: Incident | null
    choose: (e: Incident) => void
    omitted: number
    gap: number
  } = $props()
  const icons = {
    cooling: ThermometerSnowflake,
    humidity: Droplets,
    motion: Move3d,
    rotation: Rotate3d,
    gap: Unplug,
  }
</script>

<section class="panel log" aria-label="Detected events">
  <header>
    <h2>Events <span>{events.length}</span></h2>
    <select aria-label="Filter events" bind:value={filter}>
      <option value="">All types</option>
      {#each Object.entries(eventLabels) as [key, title]}<option value={key}>{title}</option>{/each}
    </select>
  </header>
  <details>
    <summary>Detection rules</summary>
    <p>
      Within 10 min, temperature falls 2 °C or humidity rises 10 percentage points. A change of 25°
      between near-rest readings suggests rotation. Acceleration outside 0.8–1.2 g suggests motion.
    </p>
    <p>
      Gaps exceed {gap} seconds without readings. Repeat changes within 5 min are grouped by type and tag.
    </p>
  </details>
  {#if omitted}<p>{omitted} earlier events omitted. Narrow the range to see them.</p>{/if}
  <div class="feed">
    {#each events as event}
      {@const Icon = icons[event.kind]}
      <button
        style:--tone={eventColors[event.kind]}
        aria-pressed={selected === event}
        onclick={() => choose(event)}
      >
        <Icon size={17} />
        <span>
          <strong>{eventLabels[event.kind]}</strong>
          <span>{label(event.sensor)} · {describe(event)}</span>
          <small>{stamp(event.time)}</small>
        </span>
      </button>
    {:else}<p>No matching events in this range.</p>
    {/each}
  </div>
</section>

<style>
  .log {
    padding: 17px 18px;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  h2 span {
    color: var(--muted);
    font: 500 13px 'Inter Variable';
    margin-left: 4px;
  }
  select {
    font-size: 13px;
    max-width: 145px;
    min-height: 36px;
    padding: 4px 8px;
    field-sizing: content;
  }
  details,
  p,
  small,
  button span {
    font-size: 12px;
    color: var(--muted);
  }
  details {
    margin: 8px 0 12px;
  }
  summary {
    color: var(--accent);
    cursor: pointer;
  }
  p {
    margin-block: 8px;
  }
  .feed {
    overflow-y: auto;
    flex: 1 1 0;
    min-height: 155px;
    scrollbar-width: thin;
  }
  button {
    display: flex;
    align-items: baseline;
    text-align: left;
    gap: 10px;
    padding: 13px 6px;
    border-top: 1px solid var(--grid);
    width: 100%;
    overflow-wrap: anywhere;
    color: var(--tone);
  }
  button:hover,
  button[aria-pressed='true'] {
    background: var(--raised);
  }
  button[aria-pressed='true'] {
    box-shadow: inset 2px 0 var(--tone);
  }
  button span,
  small,
  strong {
    display: block;
  }
  small {
    margin-top: 4px;
    color: var(--faint);
  }
  strong {
    font-size: 13px;
    font-weight: 550;
    color: var(--ink);
    margin-bottom: 2px;
  }
  @media (max-width: 1020px) {
    .feed {
      flex: auto;
      min-height: 0;
      max-height: 270px;
    }
    select {
      font-size: 16px;
      max-width: 170px;
    }
  }
</style>
