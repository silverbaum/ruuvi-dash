<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { api, localDate, type Schema } from './data'
  import AnalysisReport from './AnalysisReport.svelte'

  const limit = 10
  let open = $state(false)
  let offset = $state(0)
  let selected = $state('')
  let reports = $derived(
    open
      ? api<Schema['SavedReportList']>(
          '/api/analysis/reports?legacy=true&limit=' + limit + '&offset=' + offset,
        )
      : null,
  )
</script>

<details bind:open>
  <summary>Legacy reports</summary>
  {#if reports}
    <p>Reports from before the upgrade that could not be assigned to one site.</p>
    {#await reports}
      <p>Loading…</p>
    {:then list}
      <div class="stack">
        {#each list.items as item (item.id)}
          <button
            type="button"
            class="secondary"
            aria-expanded={selected === item.id}
            onclick={() => (selected = selected === item.id ? '' : item.id)}
          >
            {localDate(item.createdAt)} · {item.question || item.objective}
          </button>
          {#if selected === item.id}
            {#await api<Schema['SavedReportDetail']>('/api/analysis/reports/' + item.id)}
              <p>Loading…</p>
            {:then report}
              <AnalysisReport insight={report} dataExpired={report.dataExpired} />
            {:catch error}
              <p role="alert">{error.message}</p>
            {/await}
          {/if}
        {:else}
          <p>No legacy reports</p>
        {/each}
        {#if offset > 0}
          <button class="secondary" onclick={() => (offset -= limit)}>Previous</button>
        {/if}
        {#if offset + limit < list.total}
          <button class="secondary" onclick={() => (offset += limit)}>Next</button>
        {/if}
      </div>
    {:catch error}
      <p role="alert">{error.message}</p>
    {/await}
  {/if}
</details>
