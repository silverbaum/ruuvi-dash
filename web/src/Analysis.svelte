<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Sparkles, ChevronDown } from '@lucide/svelte'
  import { api, type Schema } from './data'
  import {
    analysisObjectives,
    browserTimezone,
    generateRequestId,
    windowOptions,
    type ExploreDeepLink,
    type ObjectiveId,
  } from './analysis'
  import AnalysisReport from './AnalysisReport.svelte'

  let {
    csrf,
    available,
    insight = $bindable<Schema['Insight'] | undefined>(undefined),
    open = $bindable(false),
    onViewExplore,
    onOpenStudio,
  }: {
    csrf: string
    available: boolean
    insight?: Schema['Insight']
    open?: boolean
    onViewExplore?: (target: ExploreDeepLink) => void
    onOpenStudio?: () => void
  } = $props()

  let busy = $state(false),
    period = $state('week'),
    objective = $state<ObjectiveId>('overview'),
    question = $state(''),
    password = $state(''),
    error = $state('')

  const timezone = browserTimezone()

  async function run(e: SubmitEvent) {
    e.preventDefault()
    if (busy) return
    busy = true
    error = ''
    insight = undefined
    try {
      const form = new URLSearchParams()
      if (!csrf) form.set('password', password)
      if (objective !== 'overview') form.set('objective', objective)
      if (question.trim()) form.set('question', question.trim())
      form.set('request_id', generateRequestId())
      insight = await api<Schema['Insight']>(
        '/analyze?' + new URLSearchParams({ window: period, timezone }),
        form,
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
    {#if available && !window.isSecureContext}
      <p>Open the dashboard over HTTPS or on localhost to use AI analysis.</p>
    {:else if available}
      <form onsubmit={run} class="row">
        <select
          aria-label="Analysis window"
          bind:value={period}
          disabled={busy}
          onchange={() => (insight = undefined)}
        >
          {#each windowOptions as opt}<option value={opt.key}>{opt.label}</option>{/each}
        </select>
        <select
          aria-label="Analysis objective"
          bind:value={objective}
          disabled={busy}
          onchange={() => (insight = undefined)}
        >
          {#each analysisObjectives as obj}<option value={obj.id}>{obj.label}</option>{/each}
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
        {#if onOpenStudio}
          <button type="button" class="link studio-link" onclick={onOpenStudio}>
            Open full analysis
          </button>
        {/if}
      </form>
      {#if objective === 'custom' || question}
        <label class="custom-q">
          Question
          <input
            type="text"
            maxlength="1000"
            required={objective === 'custom'}
            placeholder="Ask about overnight cooling, room differences, humidity recovery…"
            bind:value={question}
            disabled={busy}
          />
        </label>
      {/if}
      <p>
        Compare with {windowOptions.find((o) => o.key === period)?.baseline}. Sends sensor summaries and
        your time zone ({timezone}) to OpenAI.
      </p>
      {#if error}<p role="alert">{error}</p>{/if}
      {#if insight}
        <AnalysisReport
          {insight}
          periodLabel={windowOptions.find((o) => o.key === period)?.label ?? ''}
          {csrf}
          returnTo="overview"
          {onViewExplore}
        />
      {/if}
    {:else}<p>Set OPENAI_API_KEY on the server to enable on-demand comparisons.</p>{/if}
  </div>
{/if}

<style>
  .custom-q {
    margin-top: 10px;
  }
  .studio-link {
    margin-left: auto;
    font-size: 13px;
  }
</style>
