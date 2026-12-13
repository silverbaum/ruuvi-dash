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
        '/analyze?window=' + period,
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
      <p>Compare with {options.find((o) => o[0] === period)?.[2]}. Sends sensor summaries to OpenAI.</p>
      {#if error}<p role="alert">{error}</p>{/if}
      {#if insight}<p class="result" aria-live="polite">
          {#if insight.deviation}<strong>Unusual readings · </strong>{/if}{insight.analysis}
        </p>{/if}
    {:else}<p>Set OPENAI_API_KEY on the server to enable on-demand comparisons.</p>{/if}
  </div>
{/if}
