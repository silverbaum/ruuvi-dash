<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { format, label, palette, units, type Sensor, type Metric, type Schema } from './data'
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
</script>

<section class="summary" aria-label="Range summary">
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
              {#each [[st.low, old?.low], [st.mean, old?.mean], [st.high, old?.high]] as [v, before]}<td>
                  {format(v!, metric)}{#if before !== undefined}<small
                      title="Change from the earlier period"
                    >
                      {change(v!, before)}
                    </small>{/if}
                </td>{/each}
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
