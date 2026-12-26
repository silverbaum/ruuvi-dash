<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { format, label, palette, units, type Sensor, type Metric, type Schema } from './data'
  import { stamp } from './explore'
  type Range = Omit<Schema['Distribution'], 'sd'> | null | undefined
  let {
    active,
    metric,
    bounds,
    summary,
    previous = () => undefined,
  }: {
    active: Sensor[]
    metric: Metric
    bounds: { min: number; max: number }
    summary: (s: Sensor) => Range
    previous?: (s: Sensor) => Range
  } = $props()
  const y = (v: number) => 100 - (100 * (v - bounds.min)) / (bounds.max - bounds.min)
  const tick = (v: number) => Number(format(v, metric))
  function change(v: number, old: number) {
    const text = format(Math.abs(v - old), metric)
    return Number(text) === 0 ? '±0' : (v > old ? '+' : '−') + text
  }

  const tipWidth = 236
  let section = $state<HTMLElement>()
  let tip = $state<{ mac: string; left: number; top: number; below: boolean }>()
  let shown = $derived(active.find((s) => s.mac === tip?.mac))
  function show(s: Sensor, row: Element) {
    const box = section!.getBoundingClientRect()
    const pin = row.querySelector('.pin')!.getBoundingClientRect()
    const below = pin.y < (previous(s) ? 320 : 210)
    tip = {
      mac: s.mac,
      left: Math.max(0, Math.min(box.width - tipWidth, pin.x + pin.width / 2 - box.x - tipWidth / 2)),
      top: below ? pin.bottom - box.y + 8 : pin.y - box.y - 8,
      below,
    }
  }
  const hide = (s: Sensor) => {
    if (tip?.mac === s.mac) tip = undefined
  }
</script>

<svelte:window
  onkeydown={(e) => e.key === 'Escape' && (tip = undefined)}
  onpointerdown={(e) => {
    if (!(e.target as Element).closest('.track')) tip = undefined
  }}
/>

<section class="summary" aria-label="Range summary" bind:this={section}>
  <div class="panel table-wrap">
    <table>
      <thead>
        <tr>
          <th>Sensor</th>
          <th class="axis-cell">
            <div class="scale">
              <span>{tick(bounds.min)} {units[metric]}</span><span>
                {tick(bounds.max)}
                {units[metric]}
              </span>
            </div>
          </th>
          <th>Min</th><th>Avg</th><th>Max</th>
        </tr>
      </thead>
      <tbody>
        {#each active as s}
          {@const st = summary(s)}
          {@const old = previous(s)}
          {#if st}
            <tr
              style:--series={palette[s.position % palette.length]}
              onpointerenter={(e) => e.pointerType === 'mouse' && show(s, e.currentTarget)}
              onpointerleave={(e) => e.pointerType === 'mouse' && hide(s)}
            >
              <th scope="row"><i></i>{label(s)}</th>
              <td class="axis-cell">
                <button
                  type="button"
                  class="track"
                  aria-label={'Highs and lows, ' + label(s)}
                  aria-describedby={shown === s ? 'summary-tip' : undefined}
                  onfocus={(e) => show(s, e.currentTarget)}
                  onclick={(e) => show(s, e.currentTarget)}
                  onblur={() => hide(s)}
                >
                  <span class="spread" style:left={100 - y(st.low) + '%'} style:right={y(st.high) + '%'}
                  ></span>
                  <span class="pin" style:left={100 - y(st.mean) + '%'}></span>
                </button>
              </td>
              {#each [[st.low, old?.low], [st.mean, old?.mean], [st.high, old?.high]] as [v, before]}<td>
                  {format(v!, metric)}{#if before !== undefined}<small>
                      {change(v!, before)}
                    </small>{/if}
                </td>{/each}
            </tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
  {#if tip && shown && summary(shown)}
    <div
      id="summary-tip"
      class="tip"
      role="tooltip"
      style:left={tip.left + 'px'}
      style:top={tip.top + 'px'}
      style:translate={tip.below ? '0' : '0 -100%'}
      style:width={tipWidth + 'px'}
    >
      <strong>
        <i style:background={palette[shown.position % palette.length]}></i>{label(shown)}
      </strong>
      {@render values(summary(shown))}
      {#if previous(shown)}
        <strong class="earlier">Earlier period</strong>
        {@render values(previous(shown))}
      {/if}
    </div>
  {/if}
</section>

{#snippet values(r: Range)}
  {#if r}
    <dl>
      <dt>Max</dt>
      <dd>{format(r.high, metric)} {units[metric]}</dd>
      <dd class="when">{stamp(r.highTime)}</dd>
      <dt>Avg</dt>
      <dd>{format(r.mean, metric)} {units[metric]}</dd>
      <dt>Min</dt>
      <dd>{format(r.low, metric)} {units[metric]}</dd>
      <dd class="when">{stamp(r.lowTime)}</dd>
    </dl>
  {/if}
{/snippet}

<style>
  .summary {
    position: relative;
    margin-top: 24px;
  }
  .tip {
    position: absolute;
    z-index: 3;
    padding: 12px 14px;
    pointer-events: none;
    background: var(--paper);
    border: 1px solid var(--line);
    border-radius: 6px;
    box-shadow: 0 6px 26px #0003;
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .tip i {
    display: inline-block;
    width: 8px;
    height: 8px;
    margin-right: 7px;
    border-radius: 50%;
  }
  .tip strong {
    display: block;
    font-weight: 560;
  }
  .tip .earlier {
    margin-top: 10px;
    padding-top: 9px;
    border-top: 1px solid var(--grid);
    color: var(--muted);
  }
  dl {
    display: grid;
    grid-template-columns: auto auto 1fr;
    gap: 4px 10px;
    margin: 7px 0 0;
  }
  dt {
    grid-column: 1;
    color: var(--muted);
  }
  dd {
    margin: 0;
    white-space: nowrap;
  }
  .when {
    color: var(--muted);
    text-align: right;
  }
  .scale {
    display: flex;
    justify-content: space-between;
  }
  .table-wrap {
    padding: 3px 20px 8px;
    overflow: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    white-space: nowrap;
    font-size: 13px;
  }
  td,
  th {
    padding: 10px;
    text-align: right;
    font-weight: 450;
    color: var(--muted);
  }
  th:first-child {
    text-align: left;
    padding-left: 0;
    max-width: 210px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  tbody tr {
    border-top: 1px solid var(--grid);
  }
  tbody th,
  td:nth-child(4) {
    color: var(--ink);
    font-weight: 550;
  }
  td:last-child,
  th:last-child {
    padding-right: 0;
  }
  thead th,
  small {
    font-size: 12px;
  }
  small {
    margin-left: 6px;
    color: var(--muted);
    font-weight: 420;
  }
  th i {
    background: var(--series);
    display: inline-block;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    margin-right: 9px;
  }
  .axis-cell {
    width: 47%;
    padding-inline: 24px;
  }
  .track {
    display: block;
    width: 100%;
    min-height: 0;
    padding: 0;
    border: 0;
    border-radius: 0;
    cursor: default;
    height: 14px;
    position: relative;
    background: linear-gradient(var(--line), var(--line)) center / 100% 1px no-repeat;
  }
  .track:before {
    content: '';
    position: absolute;
    inset: 0;
    background: linear-gradient(to right, var(--line) 1px, transparent 1px) left center/20% 100%;
    border-right: 1px solid var(--line);
  }
  .track:after {
    content: '';
    position: absolute;
    inset: -14px 0;
  }
  .spread,
  .pin {
    position: absolute;
    top: 50%;
    border-radius: 8px;
    background: var(--series);
  }
  .spread {
    height: 6px;
    transform: translateY(-50%);
    opacity: 0.5;
  }
  .pin {
    width: 10px;
    height: 10px;
    transform: translate(-50%, -50%);
    box-shadow: 0 0 0 2px var(--paper);
  }
  @media (max-width: 1100px) {
    .axis-cell {
      padding-inline: 12px;
      width: 37%;
    }
    td,
    th {
      padding: 10px 6px;
    }
  }
  @media (max-width: 720px) {
    .table-wrap {
      padding: 0 14px;
    }
    thead {
      position: absolute;
      clip-path: inset(50%);
      width: 1px;
      height: 1px;
      overflow: hidden;
    }
    table,
    tbody {
      display: block;
    }
    tbody tr {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      align-items: center;
      padding: 11px 0;
      gap: 5px;
    }
    tbody tr:first-child {
      border-top: none;
    }
    tbody th:first-child {
      grid-column: span 2;
      max-width: none;
      font-size: 14px;
    }
    .axis-cell {
      grid-column: 1/-1;
      width: 100%;
      padding: 0;
    }
    td,
    th {
      padding: 0;
      font-size: 12px;
      text-align: left;
    }
    td:nth-child(4) {
      text-align: center;
    }
    td:nth-child(5) {
      text-align: right;
    }
    td:nth-child(3):before {
      content: 'Min ';
    }
    td:nth-child(4):before {
      content: 'Avg ';
    }
    td:nth-child(5):before {
      content: 'Max ';
    }
  }
</style>
