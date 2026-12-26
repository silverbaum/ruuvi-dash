<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { correlationColor } from '../analysis'

  type Ref = { mac: string; name?: string; label?: string }
  type CorrCell = { r: number | null; overlapPct: number; samples: number }

  let {
    data,
    mode = 'level',
    onModeChange,
    onSelectPair,
  }: {
    data: { sensors?: Ref[]; cells?: CorrCell[][]; stepMin?: number }
    mode?: string
    onModeChange?: (m: string) => void
    onSelectPair?: (macA: string, macB: string) => void
  } = $props()

  let refs = $derived(data.sensors ?? [])
  let cells = $derived(data.cells ?? [])
  let hovered = $state<{ a: string; b: string; cell: CorrCell } | null>(null)
  const name = (r: Ref) => r.name || r.label || r.mac
</script>

<div class="corr-wrap">
  <div class="corr-bar">
    <select
      class="mode"
      aria-label="Correlation mode"
      value={mode === 'change' ? 'change' : 'level'}
      onchange={(e) => onModeChange?.(e.currentTarget.value)}
    >
      <option value="level">Levels</option>
      <option value="change">Changes</option>
    </select>
    <div class="corr-readout">
      {#if hovered}
        <strong>{hovered.a} × {hovered.b}</strong>
        <span>
          {hovered.cell.r != null ? hovered.cell.r.toFixed(2) : '—'} · {hovered.cell.overlapPct}% overlap
        </span>
      {/if}
    </div>
  </div>

  {#if refs.length < 2}
    <p class="viz-empty">Choose at least two sensors</p>
  {:else}
    <div class="corr-scroll">
      <table class="corr-table">
        <thead>
          <tr>
            <th></th>
            {#each refs as r}
              <th title={name(r)}>{name(r)}</th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#each refs as ra, i}
            <tr>
              <th scope="row" title={name(ra)}>{name(ra)}</th>
              {#each refs as rb, j}
                {@const cell = cells[i]?.[j] ?? { r: null, overlapPct: 0, samples: 0 }}
                <td>
                  <button
                    type="button"
                    class="corr-cell"
                    class:diag={i === j}
                    style:background={i === j ? 'var(--raised)' : correlationColor(cell.r)}
                    disabled={i === j}
                    onmouseenter={() => (hovered = { a: name(ra), b: name(rb), cell })}
                    onfocus={() => (hovered = { a: name(ra), b: name(rb), cell })}
                    onclick={() => onSelectPair?.(ra.mac, rb.mac)}
                  >
                    {cell.r != null ? cell.r.toFixed(2) : '—'}
                  </button>
                </td>
              {/each}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<style>
  .corr-wrap {
    display: grid;
    gap: 10px;
  }
  .corr-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px 12px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .mode {
    min-height: 36px;
    padding-block: 5px;
    font-size: 13px;
  }
  .corr-readout {
    color: var(--muted);
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .corr-readout strong {
    color: var(--ink);
  }
  .corr-scroll {
    overflow-x: auto;
  }
  .corr-table {
    border-collapse: separate;
    border-spacing: 3px;
    font-size: 12px;
  }
  .corr-table th {
    color: var(--muted);
    font-weight: 500;
    max-width: 110px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    padding: 4px 6px;
    text-align: left;
  }
  .corr-table thead th {
    text-align: center;
  }
  .corr-cell {
    width: 60px;
    height: 36px;
    border-radius: 4px;
    font-size: 12px;
    font-weight: 560;
    color: var(--ink);
    border: 1px solid var(--grid);
  }
  .corr-cell.diag {
    color: var(--muted);
    opacity: 0.65;
  }
  .corr-cell:not(:disabled):hover {
    border-color: var(--accent);
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
