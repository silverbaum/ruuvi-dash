<script lang="ts">
  import { onMount } from 'svelte'
  import {
    ArrowUp,
    ArrowDown,
    Eye,
    EyeOff,
    LogOut,
    Download,
    LockKeyhole,
    Pencil,
    Plus,
    Save,
    Trash2,
    X,
  } from '@lucide/svelte'
  import { api, age, palette, sensorStatus, nowSeconds, type Schema } from './data'
  import { locationPresets, locationLabel } from './analysis'
  import EnergySettings from './EnergySettings.svelte'
  let {
    overview,
    refresh,
    now,
    openHistory,
    onLogout,
  }: {
    onLogout: () => void
    openHistory: (mac: string) => void
    now: number
    overview: Schema['Overview']
    refresh: () => Promise<void>
  } = $props()
  let admin = $state<Schema['Admin']>()
  let password = $state(''),
    error = $state(''),
    notice = $state(''),
    busy = $state(false)
  let filter = $state('All')
  const filters = ['All', 'Online', 'Offline', 'Inactive', 'Archived', 'Hidden']
  let activity = $derived(new Map(admin?.activity.map((row) => [row.mac, row])))
  let gatewayMap = $derived(new Map(admin?.gateways.map((row) => [row.mac, row])))
  let lastPost = $derived(Math.max(0, ...(admin?.gateways.map((row) => row.lastPost) ?? [])))
  let rows = $derived(
    admin?.settings.sensors.map((sensor, index) => {
      const record = activity.get(sensor.mac)
      return {
        sensor,
        index,
        record,
        status: sensorStatus(record?.samples ? record.last : undefined, now, overview),
      }
    }) ?? [],
  )
  function matches(row: (typeof rows)[number], group: string) {
    return group === 'All' || (group === 'Hidden' ? row.sensor.hidden : row.status === group)
  }
  let days = $state(90)
  let planned = $state<{ count: number; before: number }>()
  let reportDays = $state(90)
  let plannedReports = $state<{ count: number; before: number }>()
  let editingMac = $state<string | null>(null)
  let editingSensor = $derived(
    editingMac ? (admin?.settings.sensors.find((s) => s.mac === editingMac) ?? null) : null,
  )

  function parseOptionalBound(v: unknown): number | null {
    if (v === '' || v === null || v === undefined) return null
    const n = Number(v)
    return Number.isFinite(n) ? n : null
  }
  function hasSensorContext(s: Schema['SensorConfig']): boolean {
    return Boolean(
      s.location_type ||
      s.description?.trim() ||
      s.temp_min != null ||
      s.temp_max != null ||
      s.humidity_min != null ||
      s.humidity_max != null ||
      s.movement_expected != null,
    )
  }
  function formatBoundRange(
    lo: number | null | undefined,
    hi: number | null | undefined,
    unit: string,
  ): string {
    if (lo != null && hi != null) return `${lo} to ${hi} ${unit}`
    if (lo != null) return `at least ${lo} ${unit}`
    if (hi != null) return `at most ${hi} ${unit}`
    return ''
  }
  function sensorContextSummary(s: Schema['SensorConfig']): string {
    const parts: string[] = []
    if (s.location_type) parts.push(locationLabel(s.location_type))
    const temp = formatBoundRange(s.temp_min, s.temp_max, '°C')
    if (temp) parts.push(temp)
    const hum = formatBoundRange(s.humidity_min, s.humidity_max, '% RH')
    if (hum) parts.push(hum)
    if (s.movement_expected === true) parts.push('moved regularly')
    else if (s.movement_expected === false) parts.push('stationary')
    return parts.join(', ')
  }
  function closeEditor() {
    editingMac = null
  }
  function onWindowKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && editingMac) {
      e.preventDefault()
      closeEditor()
    }
  }
  $effect(() => {
    if (!notice) return
    const timer = setTimeout(() => (notice = ''), 4000)
    return () => clearTimeout(timer)
  })
  const changeFields = [
    ['temperature_change', 'Temperature (°C)'],
    ['humidity_change', 'Humidity (percentage points)'],
    ['pressure_change', 'Pressure (kPa)'],
    ['acceleration_change', 'Acceleration (g)'],
  ] as const
  let savedSettings: Schema['Settings']
  let savedGateways: string[] = []
  let newGateway = $state('')
  let checked = $state(nowSeconds())
  function sameList(a: string[], b: string[]) {
    return a.length === b.length && a.every((value, index) => value === b[index])
  }
  function commitNewGateway() {
    const mac = newGateway.trim().toUpperCase()
    if (!mac) return
    if (mac.length > 128) throw new Error('Invalid gateway MAC')
    if (admin!.settings.gateways.includes(mac)) throw new Error('Gateway already listed')
    admin!.settings.gateways = [...admin!.settings.gateways, mac].sort()
    newGateway = ''
  }
  function addGateway() {
    error = ''
    try {
      commitNewGateway()
    } catch (e) {
      error = (e as Error).message
    }
  }
  function removeGateway(mac: string) {
    admin!.settings.gateways = admin!.settings.gateways.filter((item) => item !== mac)
  }
  async function action(work: () => Promise<void>) {
    error = ''
    notice = ''
    busy = true
    try {
      await work()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
  async function load() {
    admin = await api<Schema['Admin']>('/api/admin')
    savedSettings = { ...admin.settings }
    savedGateways = [...admin.settings.gateways]
    newGateway = ''
    checked = nowSeconds()
  }
  onMount(() => {
    if (overview.csrf) action(load)
  })
  async function refreshDiagnostics(signal?: AbortSignal) {
    const result = await api<Schema['Admin']>('/api/admin', undefined, '', signal)
    if (!admin || signal?.aborted) return
    // Keep unsaved names, order and visibility while the gateway adds tags.
    const settings = admin.settings
    if (sameList(settings.gateways, savedGateways)) settings.gateways = [...result.settings.gateways]
    savedGateways = [...result.settings.gateways]
    const known = new Set(settings.sensors.map((s) => s.mac))
    const incoming = new Set(result.settings.sensors.map((s) => s.mac))
    settings.sensors = [
      ...settings.sensors.filter((s) => incoming.has(s.mac)),
      ...result.settings.sensors.filter((s) => !known.has(s.mac)),
    ]
    if (!settings.sensors.length) filter = 'All'
    admin = { ...result, settings }
    checked = nowSeconds()
  }
  $effect(() => {
    if (!overview.csrf || busy) return
    const controller = new AbortController()
    void refreshDiagnostics(controller.signal).catch((e) => {
      if (!controller.signal.aborted) error = e.message
    })
    return () => controller.abort()
  })
  async function forget(mac: string) {
    if (
      !window.confirm(
        'Forget ' +
          mac +
          '? This clears its name and settings. If it returns it will appear as a new tag.',
      )
    )
      return
    await api('/api/admin/forget', { mac }, overview.csrf)
    await Promise.all([refreshDiagnostics(), refresh()])
    notice = 'Sensor forgotten'
  }
  async function login() {
    await api('/api/login', { password })
    password = ''
    await refresh()
    if (!overview.csrf) throw new Error('Use HTTPS or localhost to sign in.')
    await load()
  }
  async function logout() {
    await api('/api/logout', {}, overview.csrf)
    onLogout()
  }
  async function save() {
    commitNewGateway()
    if (
      savedGateways.length > 0 &&
      admin!.settings.gateways.length === 0 &&
      !window.confirm(
        'Remove all allowed gateways? The next gateway that sends a valid packet will pair automatically.',
      )
    )
      return
    if (
      admin!.settings.retention < savedSettings.retention &&
      !window.confirm(
        'Reduce retention to ' +
          admin!.settings.retention +
          ' days? Older readings will be permanently deleted during cleanup.',
      )
    )
      return
    const settings = {
      ...admin!.settings,
      sensors: admin!.settings.sensors.map((s) => ({
        ...s,
        role: s.role ?? '',
        location_type: s.location_type ?? '',
        description: s.description ?? '',
        temp_min: parseOptionalBound(s.temp_min),
        temp_max: parseOptionalBound(s.temp_max),
        humidity_min: parseOptionalBound(s.humidity_min),
        humidity_max: parseOptionalBound(s.humidity_max),
        movement_expected:
          s.movement_expected === true || s.movement_expected === false ? s.movement_expected : null,
      })),
    }
    if (settings.record_on_change) {
      settings.record_interval_seconds = savedSettings.record_interval_seconds
    } else {
      settings.max_interval_seconds = savedSettings.max_interval_seconds
      for (const [field] of changeFields) settings[field] = savedSettings[field]
    }
    await api('/api/admin/settings', settings, overview.csrf)
    await Promise.all([load(), refresh()])
    notice = 'Settings saved'
  }
  function move(i: number, direction: number) {
    const list = admin!.settings.sensors
    const [item] = list.splice(i, 1)
    list.splice(i + direction, 0, item)
  }
  async function prune(confirm: boolean) {
    const before = planned?.before ?? nowSeconds() - days * 86400
    const { count } = await api<Schema['Count']>('/api/admin/prune', { before, confirm }, overview.csrf)
    if (confirm) {
      notice = count + ' readings deleted'
      planned = undefined
      await Promise.all([load(), refresh()])
    } else {
      planned = { count, before }
    }
  }
  async function pruneReports(confirm: boolean) {
    const before = plannedReports?.before ?? nowSeconds() - reportDays * 86400
    const { count } = await api<Schema['Count']>(
      '/api/analysis/reports/prune',
      { before, confirm },
      overview.csrf,
    )
    if (confirm) {
      notice = count + ' saved reports deleted'
      plannedReports = undefined
      await load()
    } else {
      plannedReports = { count, before }
    }
  }
</script>

<svelte:window onkeydown={onWindowKeydown} />

<div class="heading">
  <div>
    <h1>Settings</h1>
    <p>Manage your sensors and gateways.</p>
  </div>
  {#if overview.csrf}<button class="secondary" onclick={() => action(logout)}>
      <LogOut size={16} />Sign out
    </button>{/if}
</div>
{#if !overview.enabled}
  <div class="empty panel">
    <LockKeyhole size={32} />
    <h2>Settings are locked</h2>
    <p>Set <code>RUUVIDASH_PASSWORD</code> on the server to enable administration.</p>
  </div>
{:else if !window.isSecureContext}
  <p class="empty panel">Open Settings over HTTPS or on localhost to sign in.</p>
{:else if !overview.csrf}
  <form
    class="panel login stack"
    onsubmit={(e) => {
      e.preventDefault()
      action(login)
    }}
  >
    <LockKeyhole size={24} />
    <h2>Admin sign in</h2>
    <label>
      Password<input type="password" required autocomplete="current-password" bind:value={password} />
    </label>
    <button class="primary" disabled={busy}>Sign in</button>
  </form>
{:else if admin}
  <form
    id="admin-settings"
    class="stack"
    onsubmit={(e) => {
      e.preventDefault()
      action(save)
    }}
  >
    <section class="panel settings stack">
      <div class="sensor-heading">
        <h2>Sensors</h2>
        {#if rows.length}
          <select aria-label="Filter sensors" bind:value={filter}>
            {#each filters as group}
              <option value={group}>{group} ({rows.filter((row) => matches(row, group)).length})</option>
            {/each}
          </select>
        {/if}
      </div>
      <p>
        Hidden tags keep recording and stay out of public views and analysis. Select <strong>
          Always show
        </strong> to keep a visible tag on Overview when it stops reporting.
      </p>
      {#each rows.filter( (row) => matches(row, filter) ) as { sensor: s, index: i, record, status } (s.mac)}
        {@const configured = hasSensorContext(s)}
        {@const contextSummary = sensorContextSummary(s)}
        <div class="sensor-item">
          <div class="sensor-edit row">
            <label>
              <span class="mac-label">
                <i class="sensor-dot" style:background={palette[s.position % palette.length]}></i>
                {s.mac}
              </span>
              <input type="text" placeholder="Display name" maxlength="80" bind:value={s.name} />
            </label>
            {#if filter === 'All'}
              <button
                type="button"
                class="icon"
                aria-label={'Move ' + s.mac + ' up'}
                disabled={i === 0}
                onclick={() => move(i, -1)}
              >
                <ArrowUp size={17} />
              </button>
              <button
                type="button"
                class="icon"
                aria-label={'Move ' + s.mac + ' down'}
                disabled={i === admin.settings.sensors.length - 1}
                onclick={() => move(i, 1)}
              >
                <ArrowDown size={17} />
              </button>
            {/if}
            <button
              type="button"
              class="icon"
              aria-label={(s.hidden ? 'Show ' : 'Hide ') + s.mac}
              onclick={() => (s.hidden = !s.hidden)}
            >
              {#if s.hidden}<EyeOff size={18} />{:else}<Eye size={18} />{/if}
            </button>
            <button
              type="button"
              class="icon edit-context-btn"
              class:configured
              aria-label={'Edit analysis context for ' + s.mac}
              title={configured ? 'Edit analysis context' : 'Add analysis context'}
              onclick={() => (editingMac = s.mac)}
            >
              <Pencil size={16} />
            </button>
          </div>
          <div class="reading">
            <div class="statusline">
              <strong class:online={status === 'Online'} class:offline={status === 'Offline'}>
                {status}
              </strong>
              {#if s.hidden}<strong>Hidden</strong>{/if}
              {#if s.role === 'outdoor'}<strong class="role-tag">Outdoor</strong>{/if}
              {#if s.role === 'indoor'}<strong class="role-tag">Indoor</strong>{/if}
              {#if record}<span>{age(record.last, now)}</span>{/if}
            </div>
            <div>
              Last reading
              {#if record}
                <time datetime={new Date(record.last * 1000).toISOString()}>
                  {new Date(record.last * 1000).toLocaleString()}
                </time>
              {:else}unknown{/if}
            </div>
            <div>
              {#if record}First {new Date(record.first * 1000).toLocaleDateString()} ·
              {/if}
              {(record?.samples ?? 0).toLocaleString()}
              {record?.samples === 1 ? 'reading' : 'readings'} retained
            </div>
            {#if contextSummary || s.description?.trim()}
              <div class="context-line">
                {#if contextSummary}<span>{contextSummary}</span>{/if}
                {#if !contextSummary && s.description?.trim()}<span>{s.description.trim()}</span>{/if}
              </div>
            {/if}
          </div>
          <div class="sensor-options">
            <select
              class="role-select"
              aria-label={'Role ' + s.mac}
              value={s.role ?? ''}
              onchange={(e) => {
                const v = e.currentTarget.value as '' | 'outdoor' | 'indoor'
                s.role = v
              }}
            >
              <option value="">Role: none</option>
              <option value="outdoor">Outdoor</option>
              <option value="indoor">Indoor</option>
            </select>
            <label>
              <input
                type="checkbox"
                aria-label={'Always show ' + s.mac}
                bind:checked={s.pinned}
                disabled={s.hidden}
              />
              Always show
            </label>
            {#if record?.samples && !s.hidden}
              <button type="button" class="link" onclick={() => openHistory(s.mac)}>View history</button>
            {:else if !record?.samples}
              <button
                type="button"
                class="link"
                disabled={busy}
                onclick={() => action(() => forget(s.mac))}
              >
                Forget sensor
              </button>
            {/if}
          </div>
        </div>
      {:else}
        {#if rows.length}<p>No sensors match this filter.</p>
        {:else}<p>No sensors yet. Send a reading to <code>/request</code>.</p>{/if}
      {/each}
    </section>
    <section class="panel settings stack">
      <h2>Sensor lifecycle</h2>
      <p>
        Offline tags stay on Overview until they move to Inactive sensors. Archived tags stay in Settings
        and Explore. Fresh readings bring them back automatically.
      </p>
      <div class="thresholds">
        <label>
          Mark offline after (seconds)<input
            type="number"
            min="0"
            max="31536000"
            required
            bind:value={admin.settings.stale}
          />
        </label>
        <label>
          Move to inactive after (hours)<input
            type="number"
            min={Math.floor(admin.settings.stale / 3600) + 1}
            max="87599"
            required
            bind:value={admin.settings.inactive_hours}
          />
        </label>
        <label>
          Archive after (days)<input
            type="number"
            min={Math.floor(admin.settings.inactive_hours / 24) + 1}
            max="3650"
            required
            bind:value={admin.settings.archive_days}
          />
        </label>
      </div>
      <p>
        All intervals start at the last measurement. Archiving keeps the data until the retention period
        expires.
      </p>
    </section>
    <div class="two">
      <section class="panel settings stack">
        <h2>Gateways</h2>
        {#if admin.settings.gateways.length}
          <ul class="gateways">
            {#each admin.settings.gateways as mac (mac)}
              {@const status = gatewayMap.get(mac)}
              <li class="gateway-item">
                <div class="gateway-info">
                  <strong>{mac}</strong>
                  <div class="reading">
                    {#if status?.lastPost}
                      Last packet {age(status.lastPost, now)}
                    {:else if status}
                      No packets yet
                    {:else}
                      Unsaved
                    {/if}
                    {#if status?.lastAuthorization != null}
                      · {status.lastAuthorization
                        ? 'Authorization header included'
                        : 'No Authorization header'}
                    {/if}
                  </div>
                </div>
                <button
                  type="button"
                  class="icon"
                  aria-label={'Remove gateway ' + mac}
                  onclick={() => removeGateway(mac)}
                >
                  <Trash2 size={17} />
                </button>
              </li>
            {/each}
          </ul>
        {:else}
          <p>No gateways listed. The next gateway that sends a valid packet will pair automatically.</p>
        {/if}
        <div class="gateway-add row">
          <label>
            Add gateway MAC<input
              bind:value={newGateway}
              maxlength="128"
              placeholder="AA:BB:CC:DD:EE:FF"
              onkeydown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addGateway()
                }
              }}
            />
          </label>
          <button type="button" class="secondary" disabled={!newGateway.trim()} onclick={addGateway}>
            <Plus size={16} />Add
          </button>
        </div>
        <p>
          Leave the list empty to pair the next gateway automatically. A MAC address alone cannot verify
          the sender.
        </p>
        <div>
          <h3>Gateway authorization</h3>
          <p>
            {admin.gatewayAuthRequired
              ? 'The server requires a matching Authorization header.'
              : 'The server does not check the Authorization header.'}
          </p>
        </div>
      </section>
      <section class="panel settings stack">
        <h2>AI analysis</h2>
        <p>
          {overview.ai ? 'API key configured' : 'Set OPENAI_API_KEY on the server to enable analysis.'}
        </p>
        <label>OpenAI model<input required maxlength="128" bind:value={admin.settings.model} /></label>
        <label>
          Reasoning effort<select bind:value={admin.settings.effort}>
            {#each ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as effort}<option>
                {effort}
              </option>{/each}
          </select>
        </label>
        <label>
          Site description<textarea rows="3" maxlength="2000" bind:value={admin.settings.site}
          ></textarea>
        </label>
        <label class="inline-check">
          <input type="checkbox" bind:checked={admin.settings.auto_save_analyses} />
          Automatically save completed reports for signed-in admins
        </label>
        <label>
          Keep saved reports for (days)
          <input
            type="number"
            min="1"
            max="3650"
            required
            bind:value={admin.settings.analysis_retention}
          />
        </label>
      </section>
    </div>
  </form>
  <section class="panel settings stack maintenance">
    <h2>Diagnostics &amp; maintenance</h2>
    <p>
      As of {new Date(checked * 1000).toLocaleTimeString()}.
      <button class="link inline" disabled={busy} onclick={() => action(refreshDiagnostics)}>
        Refresh diagnostics
      </button>
    </p>
    <div class="diagnostics">
      <span>Last packet<b>{lastPost ? age(lastPost, now) : 'Never'}</b></span>
      <span>Readings<b>{admin.samples.toLocaleString()}</b></span>
      <span>Saved reports<b>{(admin.reportCount ?? 0).toLocaleString()}</b></span>
      <span>Oldest<b>{admin.oldest ? new Date(admin.oldest * 1000).toLocaleDateString() : '—'}</b></span>
      <span>Database<b>{(admin.bytes / 1048576).toFixed(2)} MB</b></span>
    </div>
    <a href="/api/admin/backup" class="secondary" download><Download size={16} />Download backup</a>
    <h3>Delete old readings</h3>
    <form
      class="row prune"
      onsubmit={(e) => {
        e.preventDefault()
        action(() => prune(false))
      }}
    >
      <label>
        Older than (days)<input
          type="number"
          min="0"
          max="36500"
          required
          bind:value={days}
          oninput={() => (planned = undefined)}
        />
      </label>
      <button class="secondary" disabled={busy}>Preview deletion</button>
    </form>
    {#if planned}
      <p>
        {planned.count} readings before {new Date(planned.before * 1000).toLocaleString()} will be permanently
        deleted.
      </p>
      <div class="row">
        <button
          class="danger"
          disabled={busy || !planned.count}
          onclick={() => action(() => prune(true))}
        >
          <Trash2 size={16} />Confirm deletion
        </button><button class="secondary" onclick={() => (planned = undefined)}>Cancel</button>
      </div>
    {/if}
    <h3>Delete old saved reports</h3>
    <form
      class="row prune"
      onsubmit={(e) => {
        e.preventDefault()
        action(() => pruneReports(false))
      }}
    >
      <label>
        Delete reports past age (days)<input
          type="number"
          min="0"
          max="36500"
          required
          bind:value={reportDays}
          oninput={() => (plannedReports = undefined)}
        />
      </label>
      <button class="secondary" disabled={busy}>Preview report deletion</button>
    </form>
    {#if plannedReports}
      <p>
        {plannedReports.count} saved reports before {new Date(
          plannedReports.before * 1000,
        ).toLocaleString()} will be permanently deleted.
      </p>
      <div class="row">
        <button
          class="danger"
          disabled={busy || !plannedReports.count}
          onclick={() => action(() => pruneReports(true))}
        >
          <Trash2 size={16} />Confirm report deletion
        </button><button class="secondary" onclick={() => (plannedReports = undefined)}>Cancel</button>
      </div>
    {/if}
  </section>
  <section class="panel settings stack recording" aria-labelledby="recording-title">
    <h2 id="recording-title">Recording</h2>
    <p>Choose how much history to keep for each sensor. Live readings always update.</p>
    <div class="thresholds">
      <label>
        Recording mode
        <select form="admin-settings" bind:value={admin.settings.record_on_change}>
          <option value={false}>Fixed interval</option>
          <option value={true}>On change</option>
        </select>
      </label>
      {#if admin.settings.record_on_change}
        <label>
          Maximum interval (seconds)
          <input
            form="admin-settings"
            type="number"
            min="1"
            max="4294967295"
            required
            bind:value={admin.settings.max_interval_seconds}
          />
        </label>
      {:else}
        <label>
          Recording interval (seconds)
          <input
            form="admin-settings"
            type="number"
            min="0"
            max="4294967295"
            required
            bind:value={admin.settings.record_interval_seconds}
          />
        </label>
      {/if}
    </div>
    {#if admin.settings.record_on_change}
      <p>
        Save a reading when any change below reaches its threshold since the last saved sample. If
        conditions stay steady, save the first reading at or after the maximum interval.
      </p>
      <div class="thresholds">
        {#each changeFields as [field, label]}
          <label>
            {label}
            <input
              form="admin-settings"
              type="number"
              min="0.000001"
              step="any"
              required
              bind:value={admin.settings[field]}
            />
          </label>
        {/each}
      </div>
      <p>Acceleration includes changes in direction, so turning a sensor can trigger a sample.</p>
    {:else}
      <p>
        Use 0 to keep every reading or 60 for one-minute spacing. Short events between samples can be
        lost.
      </p>
    {/if}
    <label>
      Keep readings for (days)
      <input
        form="admin-settings"
        type="number"
        min="1"
        max="3650"
        required
        bind:value={admin.settings.retention}
      />
    </label>
    <p>
      Automatic cleanup runs at startup and hourly. Reducing this period permanently removes older data.
    </p>
  </section>
  <div class="save">
    <button form="admin-settings" disabled={busy} class="primary"><Save size={16} />Save changes</button>
  </div>
  <EnergySettings
    {overview}
    {refresh}
    onNotice={(msg) => (notice = msg)}
    onError={(msg) => (error = msg)}
  />
{/if}
{#if editingSensor}
  {@const s = editingSensor}
  <div
    class="modal-backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) closeEditor()
    }}
  >
    <div
      class="context-dialog panel"
      role="dialog"
      aria-modal="true"
      aria-labelledby="context-dialog-title"
    >
      <header class="dialog-head">
        <div class="dialog-title">
          <i class="sensor-dot" style:background={palette[s.position % palette.length]}></i>
          <div>
            <h2 id="context-dialog-title">{s.name.trim() || s.mac}</h2>
            {#if s.name.trim()}<small>{s.mac}</small>{/if}
          </div>
        </div>
        <button type="button" class="icon" aria-label="Close analysis context" onclick={closeEditor}>
          <X size={18} />
        </button>
      </header>

      <div class="dialog-body">
        <div class="dialog-section">
          <div class="dialog-pair">
            <label>
              Location type
              <select aria-label={'Location type ' + s.mac} bind:value={s.location_type}>
                {#each locationPresets as preset}
                  <option value={preset.value}>{preset.label}</option>
                {/each}
              </select>
            </label>
            <label>
              Movement expected
              <select
                aria-label={'Movement expected ' + s.mac}
                value={s.movement_expected === true
                  ? 'true'
                  : s.movement_expected === false
                    ? 'false'
                    : ''}
                onchange={(e) => {
                  const v = e.currentTarget.value
                  s.movement_expected = v === 'true' ? true : v === 'false' ? false : null
                }}
              >
                <option value="">Unknown</option>
                <option value="false">No, stationary sensor</option>
                <option value="true">Yes, moved regularly</option>
              </select>
            </label>
          </div>
          <label>
            <span class="label-row">
              Description
              <small>{(s.description ?? '').length}/500</small>
            </span>
            <textarea
              rows="3"
              maxlength="500"
              placeholder="Room placement, ventilation, heating schedule, or window habits"
              aria-label={'Description ' + s.mac}
              bind:value={s.description}></textarea>
          </label>
        </div>

        <div class="dialog-section">
          <div class="range-group">
            <span class="range-label">Expected temperature (°C)</span>
            <div class="range-pair">
              <input
                type="number"
                step="0.1"
                placeholder="Min"
                aria-label={'Minimum expected temperature ' + s.mac}
                value={s.temp_min ?? ''}
                oninput={(e) => {
                  const raw = e.currentTarget.value.trim()
                  s.temp_min = raw === '' ? null : Number(raw)
                }}
              />
              <span class="range-sep">to</span>
              <input
                type="number"
                step="0.1"
                placeholder="Max"
                aria-label={'Maximum expected temperature ' + s.mac}
                value={s.temp_max ?? ''}
                oninput={(e) => {
                  const raw = e.currentTarget.value.trim()
                  s.temp_max = raw === '' ? null : Number(raw)
                }}
              />
            </div>
          </div>

          <div class="range-group">
            <span class="range-label">Expected humidity (%)</span>
            <div class="range-pair">
              <input
                type="number"
                min="0"
                max="100"
                step="1"
                placeholder="Min"
                aria-label={'Minimum expected humidity ' + s.mac}
                value={s.humidity_min ?? ''}
                oninput={(e) => {
                  const raw = e.currentTarget.value.trim()
                  s.humidity_min = raw === '' ? null : Number(raw)
                }}
              />
              <span class="range-sep">to</span>
              <input
                type="number"
                min="0"
                max="100"
                step="1"
                placeholder="Max"
                aria-label={'Maximum expected humidity ' + s.mac}
                value={s.humidity_max ?? ''}
                oninput={(e) => {
                  const raw = e.currentTarget.value.trim()
                  s.humidity_max = raw === '' ? null : Number(raw)
                }}
              />
            </div>
          </div>

          <p class="dialog-note">
            Expected ranges guide AI analysis only. Recording thresholds stay separate.
          </p>
        </div>
      </div>

      <footer class="dialog-foot">
        <button
          type="button"
          class="link"
          onclick={() => {
            s.location_type = ''
            s.description = ''
            s.temp_min = null
            s.temp_max = null
            s.humidity_min = null
            s.humidity_max = null
            s.movement_expected = null
          }}
        >
          Clear context
        </button>
        <button type="button" class="primary" onclick={closeEditor}>Done</button>
      </footer>
    </div>
  </div>
{/if}
{#if error || notice}<button
    class="toast"
    class:error={!!error}
    onclick={() => {
      notice = ''
      error = ''
    }}
  >
    <span role="status">{error || notice}</span> ×
  </button>{/if}

<style>
  .recording,
  .save {
    margin-top: 16px;
  }
  .sensor-heading,
  .statusline,
  .sensor-options,
  .sensor-options label {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .sensor-heading {
    justify-content: space-between;
  }
  .sensor-heading select {
    min-height: 36px;
    padding: 6px 10px;
  }
  .sensor-item,
  .thresholds {
    display: grid;
    gap: 12px 24px;
    align-items: center;
  }
  .thresholds {
    grid-template-columns: repeat(auto-fit, minmax(min(204px, 100%), 1fr));
    align-items: end;
  }
  .sensor-item {
    grid-template-columns: minmax(270px, 1fr) minmax(250px, 1fr) auto;
    border-top: 1px solid var(--grid);
    padding-top: 16px;
  }
  .reading {
    color: var(--muted);
    font-size: 13px;
    line-height: 1.7;
  }
  time {
    color: var(--ink);
  }
  .statusline strong {
    color: var(--accent);
    font-weight: 580;
  }
  .statusline .online {
    color: var(--green);
  }
  .statusline .offline {
    color: var(--danger);
  }
  .statusline .role-tag {
    color: var(--ink);
    background: var(--raised);
    border: 1px solid var(--grid);
    border-radius: 4px;
    padding: 0 6px;
    font-size: 11px;
  }
  .role-select {
    min-height: 34px;
    padding: 4px 8px;
    font-size: 13px;
  }
  .sensor-options {
    flex-direction: column;
    align-items: flex-start;
    font-size: 13px;
  }
  .sensor-options label {
    flex-direction: row;
    cursor: pointer;
    min-height: 36px;
  }
  .sensor-options input {
    accent-color: var(--accent);
    width: 17px;
    height: 17px;
    margin: 0;
    min-height: 0;
  }
  .mac-label {
    display: inline-flex;
    align-items: center;
    gap: 7px;
  }
  .sensor-dot {
    display: inline-block;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
  }
  .edit-context-btn.configured {
    color: var(--accent);
    border-color: color-mix(in srgb, var(--accent) 45%, var(--line));
    background: var(--tint);
  }
  .context-line {
    color: var(--accent);
    font-size: 12px;
    margin-top: 2px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 44ch;
  }
  .modal-backdrop {
    position: fixed;
    inset: 0;
    z-index: 20;
    background: rgba(8, 12, 10, 0.62);
    backdrop-filter: blur(3px);
    display: grid;
    place-items: center;
    padding: 20px;
  }
  .context-dialog {
    width: min(100%, 520px);
    max-height: calc(100dvh - 40px);
    overflow-y: auto;
    border: 1px solid var(--line);
    box-shadow: 0 24px 64px rgba(0, 0, 0, 0.35);
    display: grid;
  }
  .dialog-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 18px 22px 14px;
    border-bottom: 1px solid var(--grid);
  }
  .dialog-title {
    display: flex;
    align-items: center;
    gap: 11px;
    min-width: 0;
  }
  .dialog-title h2 {
    font-size: 17px;
    overflow-wrap: anywhere;
  }
  .dialog-title small {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin-top: 2px;
  }
  .dialog-body {
    padding: 18px 22px;
    display: grid;
    gap: 18px;
  }
  .dialog-section {
    display: grid;
    gap: 14px;
  }
  .dialog-section + .dialog-section {
    padding-top: 16px;
    border-top: 1px solid var(--grid);
  }
  .dialog-pair {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
  }
  .label-row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .label-row small {
    color: var(--muted);
    font-weight: 400;
  }
  .range-group {
    display: grid;
    gap: 6px;
  }
  .range-label {
    font-size: 13px;
    font-weight: 550;
  }
  .range-pair {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
    gap: 10px;
    align-items: center;
  }
  .range-sep {
    font-size: 12px;
    color: var(--muted);
  }
  .dialog-note {
    font-size: 12px;
    color: var(--muted);
  }
  .dialog-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 14px 22px 18px;
    border-top: 1px solid var(--grid);
  }
  .inline-check {
    flex-direction: row;
    align-items: center;
    gap: 10px;
    cursor: pointer;
  }
  .inline-check input {
    width: 17px;
    height: 17px;
    min-height: 0;
    margin: 0;
    accent-color: var(--accent);
  }
  @media (max-width: 640px) {
    .modal-backdrop {
      align-items: end;
      padding: 0;
    }
    .context-dialog {
      width: 100%;
      max-height: 90dvh;
      border-radius: 14px 14px 0 0;
      border-bottom: 0;
    }
    .dialog-pair {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .gateways {
    list-style: none;
    padding: 0;
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .gateway-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: 6px;
  }
  .gateway-info {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .gateway-info strong {
    display: block;
    font-size: 14px;
    font-weight: 580;
  }
  .gateway-item .icon {
    flex-shrink: 0;
    border: 1px solid var(--line);
  }
  .gateway-add {
    align-items: flex-end;
    gap: 8px;
  }
  .gateway-add label {
    flex: 1;
  }
  .gateway-add button {
    flex-shrink: 0;
  }
  @media (max-width: 1030px) {
    .sensor-item {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
    .sensor-options {
      grid-column: 1/-1;
      flex-direction: row;
      align-items: center;
      flex-wrap: wrap;
      justify-content: space-between;
    }
  }
  @media (max-width: 850px) {
    .sensor-item {
      grid-template-columns: minmax(0, 1fr);
      gap: 8px;
    }
  }
  @media (max-width: 720px) {
    .gateway-add {
      flex-wrap: wrap;
    }
    .gateway-add label,
    .gateway-add button {
      width: 100%;
    }
  }
</style>
