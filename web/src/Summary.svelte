<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { format, label, palette, units, type Sensor, type Metric, type Schema } from './data'
  let {
    active,
    metric,
    bounds,
    rangeDescription,
    summary,
    explore = false,
  }: {
    active: Sensor[]
    metric: Metric
    bounds: { min: number; max: number }
    rangeDescription: string
    summary: (s: Sensor) => Omit<Schema['Distribution'], 'sd'> | null | undefined
    explore?: boolean
  } = $props()
  const y = (v: number) => 100 - (100 * (v - bounds.min)) / (bounds.max - bounds.min)
  const tick = (v: number) => Number(format(v, metric))
</script>

<section class="summary" aria-label="Range summary">
  <div class="summary-heading">
    <div>
      <h2>Side by side</h2>
      <p class="comparison-period">{rangeDescription} in {units[metric]}</p>
    </div>
    <div class="guide">
      <span class="sample-line"></span>Min to max<span class="sample-dot"></span>Average
    </div>
  </div>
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
          <th>Min</th><th>Avg</th><th>Max</th>{#if explore}<th>Samples</th>{/if}
        </tr>
      </thead>
      <tbody>
        {#each active as s}
          {@const st = summary(s)}
          {#if st}
            <tr style:--series={palette[s.position % palette.length]}>
              <th scope="row"><i></i>{label(s)}</th>
              <td class="axis-cell">
                <div class="track" aria-hidden="true">
                  <div
                    class="spread"
                    style:left={100 - y(st.low) + '%'}
                    style:right={y(st.high) + '%'}
                  ></div>
                  <div class="pin" style:left={100 - y(st.mean) + '%'}></div>
                </div>
              </td>
              {#each [st.low, st.mean, st.high] as v}<td>
                  {format(v, metric)}<span class="measure-unit"> {units[metric]}</span>
                </td>{/each}
              {#if explore}<td>{st.count.toLocaleString()}</td>{/if}
            </tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
</section>

<style>
  .summary {
    margin-top: 24px;
  }
  .summary-heading,
  .guide,
  .scale {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .comparison-period {
    font-size: 12px;
    margin-top: 4px;
  }
  .summary-heading {
    margin-bottom: 13px;
    flex-wrap: wrap;
    gap: 12px;
  }
  .guide,
  .scale {
    font-size: 12px;
    color: var(--muted);
  }
  .guide {
    gap: 7px;
  }
  .sample-line,
  .sample-dot {
    background: var(--muted);
    height: 6px;
    border-radius: 4px;
    width: 24px;
  }
  .sample-dot {
    width: 9px;
    height: 9px;
    background: var(--ink);
    margin-left: 10px;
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
  .measure-unit {
    font-size: 12px;
  }
  .measure-unit {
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
    .measure-unit {
      display: none;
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
    .summary-heading {
      gap: 7px;
    }
    .guide {
      font-size: 11px;
      gap: 5px;
    }
    .sample-line {
      width: 14px;
    }
    .sample-dot {
      margin-left: 3px;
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
    td:nth-child(6) {
      grid-column: 3;
      grid-row: 1;
      text-align: right;
      font-size: 11px;
    }
    td:nth-child(6):after {
      content: ' samples';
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
