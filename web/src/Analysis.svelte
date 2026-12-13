<script lang="ts">
  import { Sparkles, ChevronDown } from '@lucide/svelte'
  import { api, type Schema } from './data'
  let { csrf, available }: { csrf: string; available: boolean } = $props()
  let open = $state(false),
    busy = $state(false),
    period = $state('week'),
    password = $state(''),
    error = $state('')
  let insight = $state<Schema['Insight']>()
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  function gap(seconds: number) {
    if (seconds < 60) return seconds + ' s'
    if (seconds < 3600) return Math.round(seconds / 60) + ' min'
    return +(seconds / 3600).toFixed(1) + ' h'
  }
  const options = [
    ['hour', 'Last hour', 'the same hour on the previous 3 days'],
    ['day', 'Last day', 'the previous 6 days'],
    ['week', 'Last week', 'the previous 3 weeks'],
    ['month', 'Last 4 weeks', 'the previous 4 weeks'],
  ]
  async function run(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    insight = undefined
    try {
      insight = await api<Schema['Insight']>(
        '/analyze?' + new URLSearchParams({ window: period, timezone }),
        new URLSearchParams(csrf ? {} : { password }),
        csrf,
      )
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
      password = ''
    }
  }
</script>

<button class="secondary ai" aria-expanded={open} onclick={() => (open = !open)}>
  <Sparkles size={17} />AI analysis<ChevronDown size={15} />
</button>
{#if open}
  <div class="panel analysis">
    {#if available}
      <form onsubmit={run} class="row">
        <select
          aria-label="Analysis window"
          bind:value={period}
          disabled={busy}
          onchange={() => (insight = undefined)}
        >
          {#each options as opt}<option value={opt[0]}>{opt[1]}</option>{/each}
        </select>
        {#if !csrf}<input
            aria-label="Password"
            required
            type="password"
            placeholder="Admin password"
            autocomplete="current-password"
            bind:value={password}
          />{/if}
        <button class="primary" disabled={busy}>{busy ? 'Analyzing…' : 'Analyze'}</button>
      </form>
      <p>
        Compare with {options.find((o) => o[0] === period)?.[2]}. Sends sensor summaries and your time
        zone ({timezone}) to OpenAI.
      </p>
      {#if error}<p role="alert">{error}</p>{/if}
      {#if insight}
        <section class="result" aria-live="polite" aria-label="Analysis report">
          <div class="report-meta">
            <strong>{options.find((o) => o[0] === period)?.[1]}</strong>
            <span>{new Date(insight.asOf * 1000).toLocaleString()} · {insight.timezone}</span>
          </div>
          <p class="lead">{insight.analysis}</p>
          {#each insight.findings as finding, index}
            <details open={index === 0}>
              <summary>
                <span
                  class="importance"
                  class:unusual={finding.importance === 'unusual'}
                  class:positive={finding.importance === 'positive'}
                >
                  {finding.importance}
                </span>
                <strong>{finding.title}</strong>
                <ChevronDown size={16} />
              </summary>
              <div class="evidence">
                <p>{finding.evidence}</p>
                {#if finding.explanation}
                  <p><strong>Possible explanation</strong> {finding.explanation}</p>
                {/if}
                {#if finding.recommendation}
                  <p><strong>Suggested check</strong> {finding.recommendation}</p>
                {/if}
                <span class="confidence">{finding.confidence} confidence in this observation</span>
              </div>
            </details>
          {/each}
          <details class="coverage">
            <summary><strong>Data coverage</strong><ChevronDown size={16} /></summary>
            <p>
              Percentages show how much time the readings represent. Each reading counts until the next
              one or the freshness limit.
            </p>
            <ul>
              {#each insight.coverage as sensor}
                <li>
                  <strong>{sensor.sensor}</strong>
                  {#if !sensor.fresh}<span class="unusual">Stale at analysis time</span>{/if}
                  <span>Selected period {sensor.focus}%</span>
                  <span>Baseline {sensor.baseline}%</span>
                  <span>Longest gap {gap(sensor.longestGap)}</span>
                </li>
              {/each}
            </ul>
          </details>
          <p>{insight.quality}</p>
        </section>
      {/if}
    {:else}<p>Set OPENAI_API_KEY on the server to enable on-demand comparisons.</p>{/if}
  </div>
{/if}

<style>
  .result {
    overflow-wrap: anywhere;
    border-top: 1px solid var(--line);
    padding-top: 18px;
  }
  .report-meta,
  summary,
  li {
    display: flex;
    align-items: center;
    gap: 6px 12px;
    flex-wrap: wrap;
  }
  .report-meta,
  .confidence,
  li {
    color: var(--muted);
    font-size: 13px;
  }
  .result strong,
  .lead,
  .evidence p:first-child {
    color: var(--ink);
  }
  .lead {
    margin: 10px 0 18px;
    font-size: 16px;
  }
  details {
    border-top: 1px solid var(--grid);
  }
  summary {
    cursor: pointer;
    list-style: none;
    padding: 13px 0;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  summary strong {
    flex: 1;
    min-width: 0;
  }
  summary :global(svg) {
    color: var(--muted);
  }
  details[open] summary :global(svg) {
    transform: rotate(180deg);
  }
  .importance,
  .confidence {
    display: inline-block;
  }
  .importance::first-letter,
  .confidence::first-letter {
    text-transform: uppercase;
  }
  .importance {
    font-size: 13px;
    color: var(--accent);
    min-width: 7em;
    font-weight: 600;
  }
  .unusual {
    color: var(--danger);
  }
  .positive {
    color: var(--green);
  }
  .evidence {
    display: grid;
    gap: 8px;
    padding-bottom: 16px;
  }
  .evidence strong {
    margin-right: 5px;
  }
  ul {
    padding: 0;
    list-style: none;
  }
  li {
    padding: 8px 0;
  }
  li strong {
    margin-right: auto;
  }
  @media (max-width: 600px) {
    .importance {
      width: 100%;
    }
    li strong {
      width: 100%;
    }
    .result p {
      margin-top: 0;
    }
  }
</style>
