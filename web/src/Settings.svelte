<script lang="ts">
  import { flushSync, onMount } from 'svelte'
  import { ArrowDown, ArrowUp, ChevronDown, Download, LogOut, Plus, Save, Trash2 } from '@lucide/svelte'
  import {
    api,
    age,
    localDate,
    gatewayName,
    palette,
    sensorStatus,
    nowSeconds,
    type Schema,
  } from './data'
  import EnergySettings from './EnergySettings.svelte'
  import LegacyReports from './LegacyReports.svelte'
  let {
    overview,
    refresh,
    now,
    openHistory,
    onLogout,
    gatewayId = null,
    tab = $bindable<Tab>(location.hash === '#tariff' ? 'energy' : 'sensors'),
    dirty = $bindable(false),
    onGateways,
  }: {
    onLogout: () => void
    openHistory: (mac: string) => void
    now: number
    overview: Schema['Overview']
    refresh: () => Promise<void>
    gatewayId?: number | null
    tab?: Tab
    dirty?: boolean
    onGateways?: (gateways: Schema['GatewayStatus'][]) => void
  } = $props()
  let admin = $state<Schema['Admin']>()
  let password = $state(''),
    error = $state(''),
    notice = $state(''),
    busy = $state(false)
  const siteTabs = [
    ['sensors', 'Sensors'],
    ['energy', 'Energy'],
  ] as const
  const globalTabs = [
    ['gateways', 'Gateways'],
    ['ai', 'AI'],
    ['data', 'Data'],
  ] as const
  const tabs = [...siteTabs, ...globalTabs] as const
  type Tab = (typeof tabs)[number][0]
  function switchTab(event: KeyboardEvent) {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key]
    if (!step) return
    event.preventDefault()
    const next = (tabs.findIndex(([id]) => id === tab) + step + tabs.length) % tabs.length
    tab = tabs[next][0]
    const list = event.currentTarget as HTMLElement
    list.querySelectorAll('button')[next].focus()
  }
  // Show the tab with the first invalid field so the browser can point at it.
  let revealing = false
  function reveal(event: Event) {
    if (revealing) return
    revealing = true
    setTimeout(() => (revealing = false))
    const field = event.target as HTMLElement
    const panel = field.closest<HTMLElement>('[data-tab]')
    const section = field.closest('details')
    if (section) section.open = true
    flushSync(() => (tab = panel!.dataset.tab as Tab))
  }
  let filter = $state('All')
  const filters = ['All', 'Online', 'Offline', 'Inactive', 'Hidden']
  let activity = $derived(new Map(admin?.activity.map((row) => [row.mac, row])))
  let gatewayMap = $derived(new Map(admin?.gateways.map((row) => [row.mac, row])))
  // Follows saved gateways, so a pending removal can't point the form at another site.
  let activeGateway = $derived(
    admin?.gateways.find((g) => g.id === gatewayId) ?? admin?.gateways[0] ?? null,
  )
  let activeMac = $derived(activeGateway?.mac ?? '')
  // The first gateway adopts the existing energy settings, so pairing keeps the form and its edits.
  let energyMountKey = $state(Symbol())
  let energySite: number | null = null
  $effect.pre(() => {
    const site = activeGateway?.id ?? null
    if (energySite != null && site !== energySite) energyMountKey = Symbol()
    energySite = site
  })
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
  let siteRows = $derived(
    activeMac ? rows.filter((row) => (row.record?.gateway ?? '') === activeMac) : rows,
  )
  let waitingRows = $derived(
    activeMac
      ? rows.filter((row) => {
          const gw = row.record?.gateway ?? ''
          return !gw || !gatewayMap.has(gw)
        })
      : [],
  )
  let filterPool = $derived([...siteRows, ...waitingRows])
  let visibleSiteRows = $derived(siteRows.filter((row) => matches(row, filter)))
  let visibleWaitingRows = $derived(waitingRows.filter((row) => matches(row, filter)))
  function gatewayLabel(mac: string) {
    const status = gatewayMap.get(mac)
    return status ? gatewayName('', status.id) : 'Name'
  }
  let days = $state(90)
  let target = $state<'readings' | 'reports'>('readings')
  let planned = $state<{ count: number; before: number }>()
  let editingMac = $state<string | null>(null)
  let lastActiveMac = ''
  $effect(() => {
    const mac = activeMac
    if (lastActiveMac && mac !== lastActiveMac) {
      editingMac = null
      filter = 'All'
    }
    lastActiveMac = mac
  })
  function parseOptionalBound(v: unknown): number | null {
    if (v === '' || v === null || v === undefined) return null
    const n = Number(v)
    return Number.isFinite(n) ? n : null
  }
  $effect(() => {
    if (!notice) return
    const timer = setTimeout(() => (notice = ''), 4000)
    return () => clearTimeout(timer)
  })
  const changeFields = [
    ['temperature_change', 'Temperature (°C)'],
    ['humidity_change', 'Humidity (%)'],
    ['pressure_change', 'Pressure (kPa)'],
    ['acceleration_change', 'Acceleration (g)'],
  ] as const
  let savedSettings = $state.raw<Schema['Settings']>()
  let savedGateways: string[] = []
  let energy = $state<ReturnType<typeof EnergySettings>>()
  let energyDirty = $state(false)
  let scrollToTariff = $state(location.hash === '#tariff')
  let newGateway = $state('')
  let changed = $derived(
    !!admin && (!!newGateway.trim() || JSON.stringify(admin.settings) !== JSON.stringify(savedSettings)),
  )
  $effect(() => {
    dirty = changed || energyDirty
  })
  export function isBusy() {
    return busy
  }
  export function discard() {
    if (admin && savedSettings) {
      admin.settings = structuredClone($state.snapshot(savedSettings))
      newGateway = ''
    }
    energy?.discard()
  }
  function valuesFor(gateways: string[], ...sources: Record<string, string>[]) {
    return Object.fromEntries(
      gateways.flatMap((mac) => {
        const value = sources.map((vals) => vals?.[mac]).find((v) => v != null)
        return value == null ? [] : [[mac, value]]
      }),
    )
  }
  // A blank site for the first gateway would erase the description it adopts on the server.
  function valuesToSave(values: Record<string, string>) {
    return Object.fromEntries(
      Object.entries(values).filter(
        ([mac, value]) =>
          admin!.settings.gateways.includes(mac) && (value.trim() || savedGateways.includes(mac)),
      ),
    )
  }
  function commitNewGateway() {
    const mac = newGateway.trim().toUpperCase()
    if (!mac) return
    if (mac.length > 128) throw new Error('Invalid gateway MAC')
    if (admin!.settings.gateways.includes(mac)) throw new Error('Gateway already listed')
    admin!.settings.gateways.push(mac)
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
    const { settings } = admin!
    if (savedGateways.includes(mac)) {
      const name = settings.gateway_names[mac] || gatewayLabel(mac)
      if (
        !window.confirm(
          `Remove ${name}? Saving permanently deletes its sensors and their readings, all analysis reports for this site or those sensors, meter readings, energy settings, meter imports, and models. This can’t be undone.`,
        )
      )
        return
    } else {
      delete settings.gateway_names[mac]
      delete settings.gateway_sites[mac]
    }
    settings.gateways = settings.gateways.filter((item) => item !== mac)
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
    replaceAdmin(await api<Schema['Admin']>('/api/admin'))
  }
  function replaceAdmin(res: Schema['Admin']) {
    res.settings.gateway_names = valuesFor(res.settings.gateways, res.settings.gateway_names)
    res.settings.gateway_sites = valuesFor(res.settings.gateways, res.settings.gateway_sites)
    admin = res
    savedSettings = structuredClone($state.snapshot(admin.settings))
    savedGateways = [...admin.settings.gateways]
    newGateway = ''
    onGateways?.(admin.gateways)
  }
  onMount(() => {
    if (overview.csrf) action(load)
  })
  async function refreshDiagnostics(signal?: AbortSignal) {
    const result = await api<Schema['Admin']>('/api/admin', undefined, '', signal)
    if (!admin || signal?.aborted) return
    // Keep unsaved names, site notes, order and visibility while gateways add tags.
    const settings = admin.settings
    if (admin.gateways.some((g) => !result.gateways.some((current) => current.id === g.id))) {
      if (changed || energyDirty) {
        error = 'Gateways changed. Reload settings before saving.'
        return
      }
      // Refetching here would overwrite edits made in the meantime.
      replaceAdmin(result)
      return
    }
    const paired = !savedGateways.length && result.gateways.length > 0
    if (paired) {
      if (settings.site !== savedSettings!.site)
        settings.gateway_sites[result.gateways[0].mac] = settings.site
      settings.site = result.settings.site
    }
    const added = settings.gateways.filter((mac) => !savedGateways.includes(mac))
    const removed = savedGateways.filter((mac) => !settings.gateways.includes(mac))
    savedGateways = [...result.settings.gateways]
    settings.gateways = [
      ...new Set([...savedGateways.filter((mac) => !removed.includes(mac)), ...added]),
    ]
    const currentNames = result.settings.gateway_names
    const currentSites = result.settings.gateway_sites
    const kept = [...new Set([...savedGateways, ...added])]
    settings.gateway_names = valuesFor(kept, settings.gateway_names, currentNames)
    settings.gateway_sites = valuesFor(kept, settings.gateway_sites, currentSites)
    const merge = (list: Schema['SensorConfig'][]) => {
      const known = new Set(list.map((s) => s.mac))
      const incoming = new Set(result.settings.sensors.map((s) => s.mac))
      return [
        ...list.filter((s) => incoming.has(s.mac)),
        ...result.settings.sensors.filter((s) => !known.has(s.mac)),
      ]
    }
    savedSettings = {
      ...savedSettings!,
      site: result.settings.site,
      gateways: savedGateways,
      gateway_names: valuesFor(savedGateways, savedSettings!.gateway_names, currentNames),
      gateway_sites: valuesFor(savedGateways, savedSettings!.gateway_sites, currentSites),
      sensors: structuredClone(merge(savedSettings!.sensors)),
    }
    settings.sensors = merge(settings.sensors)
    if (!settings.sensors.length) filter = 'All'
    admin = { ...result, settings }
    onGateways?.(result.gateways)
    if (paired) await energy?.refreshSensors()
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
    if (!window.confirm('Forget ' + mac + '? Its name and settings are deleted.')) return
    await api('/api/admin/forget', { mac }, overview.csrf)
    await Promise.all([refreshDiagnostics(), energy?.refreshSensors(), refresh()])
    notice = 'Sensor forgotten'
  }
  async function login() {
    await api('/api/login', { password })
    password = ''
    try {
      await refresh()
    } catch (e) {
      throw new Error(
        e instanceof TypeError
          ? 'Couldn’t confirm your sign-in. Check your network connection, then reload the page.'
          : 'A server problem prevented sign-in confirmation. Reload the page and try again shortly.',
      )
    }
    if (!overview.csrf)
      throw new Error(
        'Couldn’t confirm your sign-in. Allow cookies for this site, then reload the page and try again.',
      )
    await load()
  }
  async function logout() {
    await api('/api/logout', {}, overview.csrf)
    onLogout()
  }
  function confirmSettings() {
    const { gateways, retention } = admin!.settings
    if (
      savedGateways.length > 0 &&
      gateways.length === 0 &&
      !window.confirm('Remove all gateways? The next one to send data will pair automatically.')
    )
      return false
    return (
      retention >= savedSettings!.retention ||
      window.confirm('Delete readings older than ' + retention + ' days? This can’t be undone.')
    )
  }
  async function saveSettings() {
    const old = savedSettings!
    const removed = savedGateways.filter((mac) => !admin!.settings.gateways.includes(mac))
    const settings = {
      ...admin!.settings,
      expected_gateway_ids: admin!.gateways.map((g) => g.id),
      gateway_names: valuesToSave(admin!.settings.gateway_names),
      gateway_sites: valuesToSave(admin!.settings.gateway_sites),
      sensors: admin!.settings.sensors
        .filter((s) => !removed.includes(activity.get(s.mac)?.gateway ?? ''))
        .map((s) => ({
          ...s,
          description: s.description ?? '',
          temp_min: parseOptionalBound(s.temp_min),
          temp_max: parseOptionalBound(s.temp_max),
          humidity_min: parseOptionalBound(s.humidity_min),
          humidity_max: parseOptionalBound(s.humidity_max),
          movement_expected: s.movement_expected ?? null,
        })),
    }
    if (settings.record_on_change) {
      settings.record_interval_seconds = old.record_interval_seconds
    } else {
      settings.max_interval_seconds = old.max_interval_seconds
      for (const [field] of changeFields) settings[field] = old[field]
    }
    await api('/api/admin/settings', settings, overview.csrf)
    await load()
  }
  async function save() {
    commitNewGateway()
    if (!confirmSettings()) return
    const removingActive = !!activeMac && !admin!.settings.gateways.includes(activeMac)
    // Saving settings can change the active site, so its energy edits go first.
    if (energyDirty && !removingActive) await energy!.saveConfig()
    if (changed) await saveSettings()
    await energy?.refreshSensors()
    await refresh()
    notice = 'Saved'
  }
  function move(from: number, to: number) {
    const list = admin!.settings.sensors
    const [item] = list.splice(from, 1)
    list.splice(to, 0, item)
  }
  async function prune(confirm: boolean) {
    const before = planned?.before ?? nowSeconds() - days * 86400
    const { count } = await api<Schema['Count']>(
      target === 'readings' ? '/api/admin/prune' : '/api/analysis/reports/prune',
      { before, confirm },
      overview.csrf,
    )
    if (!confirm) {
      planned = { count, before }
      return
    }
    planned = undefined
    await Promise.all([refreshDiagnostics(), refresh()])
    notice = count.toLocaleString() + ' ' + target + ' deleted'
  }
</script>

{#snippet sensorList(list: typeof rows)}
  {#each list as { sensor: s, index: i, record, status }, position (s.mac)}
    {@const open = editingMac === s.mac}
    <div class="sensor-item" data-mac={s.mac}>
      <i class="sensor-dot" style:background={palette[s.position % palette.length]}></i>
      <input
        class="name"
        type="text"
        aria-label={'Name ' + s.mac}
        placeholder={s.mac}
        maxlength="80"
        bind:value={s.name}
      />
      <span class="seen" class:online={status === 'Online'} class:offline={status === 'Offline'}>
        {#if record}
          <time
            datetime={new Date(record.last * 1000).toISOString()}
            title={new Date(record.last * 1000).toLocaleString()}
          >
            {status === 'Online' ? 'Online' : age(record.last, now)}
          </time>
        {:else}No data{/if}
      </span>
      <select
        aria-label={'Visibility ' + s.mac}
        value={s.hidden ? 'hidden' : s.pinned ? 'always' : 'active'}
        onchange={(e) => {
          s.hidden = e.currentTarget.value === 'hidden'
          s.pinned = e.currentTarget.value === 'always'
        }}
      >
        <option value="active">Show</option>
        <option value="always">Always show</option>
        <option value="hidden">Hide</option>
      </select>
      <button
        type="button"
        class="icon"
        aria-label={'Edit ' + s.mac}
        aria-expanded={open}
        onclick={() => (editingMac = open ? null : s.mac)}
      >
        <ChevronDown size={18} />
      </button>
      {#if open}
        <div class="editor">
          <label>
            Movement
            <select
              aria-label={'Movement ' + s.mac}
              value={s.movement_expected == null ? '' : String(s.movement_expected)}
              onchange={(e) => {
                const v = e.currentTarget.value
                s.movement_expected = v ? v === 'true' : null
              }}
            >
              <option value="">Unknown</option>
              <option value="false">Stays put</option>
              <option value="true">Moves often</option>
            </select>
          </label>
          {@render range(s, 'temp', 'Normal temperature (°C)', -100, 100, '0.1')}
          {@render range(s, 'humidity', 'Normal humidity (%)', 0, 100, '1')}
          <label class="wide">
            Notes for AI analysis
            <textarea aria-label={'Notes ' + s.mac} rows="2" maxlength="600" bind:value={s.description}
            ></textarea>
          </label>
          <div class="wide foot">
            <span>
              {#if s.name}{s.mac} ·{/if}
              {(record?.samples ?? 0).toLocaleString()}
              {record?.samples === 1 ? 'reading' : 'readings'}
            </span>
            {#if filter === 'All' && list.length > 1}
              <button
                type="button"
                class="icon"
                aria-label={'Move ' + s.mac + ' up'}
                disabled={!position}
                onclick={() => move(i, list[position - 1].index)}
              >
                <ArrowUp size={17} />
              </button>
              <button
                type="button"
                class="icon"
                aria-label={'Move ' + s.mac + ' down'}
                disabled={position === list.length - 1}
                onclick={() => move(i, list[position + 1].index)}
              >
                <ArrowDown size={17} />
              </button>
            {/if}
            {#if !record?.samples}
              <button
                type="button"
                class="link"
                disabled={busy}
                onclick={() => action(() => forget(s.mac))}
              >
                Forget
              </button>
            {:else if !s.hidden}
              <button type="button" class="link" onclick={() => openHistory(s.mac)}> History </button>
            {/if}
          </div>
        </div>
      {/if}
    </div>
  {/each}
{/snippet}

<div class="heading">
  {#if overview.csrf}
    <h1 class="sr-only">Settings</h1>
    <div class="tabs" role="tablist" tabindex="-1" aria-label="Settings" onkeydown={switchTab}>
      {#each siteTabs as [id, name]}
        <button
          type="button"
          role="tab"
          tabindex={tab === id ? 0 : -1}
          aria-selected={tab === id}
          aria-controls={'settings-' + id}
          onclick={() => (tab = id)}
        >
          {name}
        </button>
      {/each}
      <span class="tab-sep" aria-hidden="true"></span>
      {#each globalTabs as [id, name]}
        <button
          type="button"
          role="tab"
          tabindex={tab === id ? 0 : -1}
          aria-selected={tab === id}
          aria-controls={'settings-' + id}
          onclick={() => (tab = id)}
        >
          {name}
        </button>
      {/each}
    </div>
    <button class="icon" aria-label="Sign out" title="Sign out" onclick={() => action(logout)}>
      <LogOut size={18} />
    </button>
  {:else}
    <h1>Settings</h1>
  {/if}
</div>
{#if !overview.enabled}
  <div class="empty panel">
    <h2>Settings are locked</h2>
    <p>Set <code>RUUVIDASH_PASSWORD</code> on the server first.</p>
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
    <h2>Sign in</h2>
    <label>
      Password<input type="password" required autocomplete="current-password" bind:value={password} />
    </label>
    <button class="primary" disabled={busy}>Sign in</button>
  </form>
{:else if admin}
  <form
    oninvalidcapture={reveal}
    onsubmit={(e) => {
      e.preventDefault()
      action(save)
    }}
  >
    <fieldset class="settings-fieldset" disabled={busy}>
      <div
        id="settings-sensors"
        data-tab="sensors"
        role="tabpanel"
        aria-label="Sensors"
        hidden={tab !== 'sensors'}
      >
        <section class="panel sensors">
          {#if filterPool.length}
            <select class="filter" aria-label="Filter sensors" bind:value={filter}>
              {#each filters as group}
                {@const count = filterPool.filter((row) => matches(row, group)).length}
                {#if count || group === filter}
                  <option value={group}>{group === 'All' ? 'All sensors' : group} ({count})</option>
                {/if}
              {/each}
            </select>
          {/if}
          {@render sensorList(visibleSiteRows)}
          {#if visibleWaitingRows.length}
            <details class="gateway" open>
              <summary>
                <ChevronDown size={18} /><strong>Waiting for next reading</strong>
                <span>{visibleWaitingRows.length}</span>
              </summary>
              {@render sensorList(visibleWaitingRows)}
            </details>
          {/if}
          {#if !visibleSiteRows.length && !visibleWaitingRows.length}
            <p>{rows.length ? 'No sensors on this gateway yet' : 'No sensors yet'}</p>
          {/if}
        </section>
        <section class="panel settings">
          <div class="fields">
            <label class="wide">
              About this place
              {#if activeMac}
                <textarea rows="3" maxlength="2000" bind:value={admin.settings.gateway_sites[activeMac]}
                ></textarea>
              {:else}
                <textarea rows="3" maxlength="2000" bind:value={admin.settings.site}></textarea>
              {/if}
            </label>
          </div>
        </section>
      </div>

      <div
        id="settings-energy"
        data-tab="energy"
        role="tabpanel"
        aria-label="Energy"
        hidden={tab !== 'energy'}
      >
        {#key energyMountKey}
          <EnergySettings
            bind:this={energy}
            bind:dirty={energyDirty}
            bind:scrollToTariff
            {overview}
            {refresh}
            gatewayId={activeGateway?.id ?? null}
            onNotice={(msg) => (notice = msg)}
            onError={(msg) => (error = msg)}
          />
        {/key}
      </div>

      <div
        id="settings-gateways"
        data-tab="gateways"
        role="tabpanel"
        aria-label="Gateways"
        hidden={tab !== 'gateways'}
      >
        <section class="panel settings stack">
          {#if admin.settings.gateways.length}
            <ul class="gateways">
              {#each admin.settings.gateways as mac (mac)}
                {@const status = gatewayMap.get(mac)}
                <li>
                  <input
                    class="name"
                    type="text"
                    aria-label={'Name gateway ' + mac}
                    placeholder={gatewayLabel(mac)}
                    maxlength="80"
                    bind:value={admin.settings.gateway_names[mac]}
                  />
                  <span class="mac">
                    {mac}
                    {#if admin.gateways.length > 1 && status?.id === activeGateway?.id}
                      <span class="site-badge">Active</span>
                    {/if}
                  </span>
                  <span class="seen">
                    {status?.lastPost ? age(status.lastPost, now) : status ? 'No data' : 'Not saved'}
                    {#if status?.lastAuthorization}· sends authorization{/if}
                  </span>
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
            <p>The next gateway to send data pairs automatically.</p>
          {/if}
          <div class="gateway-add">
            <input
              aria-label="Gateway MAC"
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
            <button type="button" class="secondary" disabled={!newGateway.trim()} onclick={addGateway}>
              <Plus size={16} />Add
            </button>
          </div>
          {#if admin.gatewayAuthRequired}<p>
              Gateways must send the authorization set on the server.
            </p>{/if}
        </section>
      </div>

      <div id="settings-ai" data-tab="ai" role="tabpanel" aria-label="AI" hidden={tab !== 'ai'}>
        <section class="panel settings stack">
          {#if !overview.ai}<p>Set <code>OPENAI_API_KEY</code> on the server to use AI analysis.</p>{/if}
          <div class="fields">
            <label>
              OpenAI model<input required maxlength="128" bind:value={admin.settings.model} />
            </label>
            <label>
              Reasoning effort
              <select bind:value={admin.settings.effort}>
                {#each ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as effort}
                  <option>{effort}</option>
                {/each}
              </select>
            </label>
            <label>
              Save reports automatically
              <input type="checkbox" bind:checked={admin.settings.auto_save_analyses} />
            </label>
            <label>
              Keep reports for (days)
              <input
                type="number"
                min="1"
                max="3650"
                required
                bind:value={admin.settings.analysis_retention}
              />
            </label>
          </div>
        </section>
      </div>

      <div id="settings-data" data-tab="data" role="tabpanel" aria-label="Data" hidden={tab !== 'data'}>
        <section class="panel settings recording" aria-label="Recording">
          <h2>Recording</h2>
          <div class="fields">
            <label>
              Save a reading
              <select bind:value={admin.settings.record_on_change}>
                <option value={false}>Fixed interval</option>
                <option value={true}>On change</option>
              </select>
            </label>
            {#if admin.settings.record_on_change}
              {#each changeFields as [field, name]}
                <label>
                  {name}
                  <input
                    type="number"
                    min="0.000001"
                    step="any"
                    required
                    bind:value={admin.settings[field]}
                  />
                </label>
              {/each}
              <label>
                At least every (seconds)
                <input
                  type="number"
                  min="1"
                  max="4294967295"
                  required
                  bind:value={admin.settings.max_interval_seconds}
                />
              </label>
            {:else}
              <label>
                <span>Every (seconds)<small>0 saves every reading</small></span>
                <input
                  type="number"
                  min="0"
                  max="4294967295"
                  required
                  bind:value={admin.settings.record_interval_seconds}
                />
              </label>
            {/if}
            <label>
              <span>Keep readings for (days)<small>Older readings are deleted</small></span>
              <input type="number" min="1" max="3650" required bind:value={admin.settings.retention} />
            </label>
          </div>
        </section>
        <section class="panel settings">
          <div class="fields">
            <label>
              Offline after (seconds)
              <input type="number" min="0" max="31536000" required bind:value={admin.settings.stale} />
            </label>
            <label>
              Inactive after (days)
              <input
                type="number"
                min={Math.floor(admin.settings.stale / 86400) + 1}
                max="3650"
                required
                bind:value={admin.settings.inactive_days}
              />
            </label>
            <label>
              Hide inactive sensors on Overview
              <input type="checkbox" bind:checked={admin.settings.hide_inactive} />
            </label>
          </div>
        </section>
      </div>

      {#if changed || energyDirty}
        <div class="save">
          <button class="primary"><Save size={16} />Save changes</button>
        </div>
      {/if}
    </fieldset>
  </form>

  <div class="data-tools" hidden={tab !== 'data'}>
    <section class="panel settings stack">
      <div class="facts">
        <span>Readings<b>{admin.samples.toLocaleString()}</b></span>
        <span>
          Since<b>{admin.oldest ? new Date(admin.oldest * 1000).toLocaleDateString() : '—'}</b>
        </span>
        <span>Reports<b>{(admin.reportCount ?? 0).toLocaleString()}</b></span>
        <span>Size<b>{(admin.bytes / 1048576).toFixed(1)} MB</b></span>
      </div>
      <a href="/api/admin/backup" class="secondary" download><Download size={16} />Download backup</a>
      {#if tab === 'data' && admin.reportCount}
        {#key admin.reportCount}<LegacyReports />{/key}
      {/if}
      <form
        class="prune"
        onsubmit={(e) => {
          e.preventDefault()
          action(() => prune(false))
        }}
      >
        <span>Delete</span>
        <select aria-label="What to delete" bind:value={target} onchange={() => (planned = undefined)}>
          <option value="readings">readings</option>
          <option value="reports">reports</option>
        </select>
        <span>older than</span>
        <input
          aria-label="Older than (days)"
          type="number"
          min="0"
          max="36500"
          required
          bind:value={days}
          oninput={() => (planned = undefined)}
        />
        <span>days</span>
        {#if !planned}<button class="secondary" disabled={busy}>Delete…</button>{/if}
      </form>
      {#if planned}
        <div class="confirm">
          <p>
            {planned.count
              ? `Delete ${planned.count.toLocaleString()} ${target} from before ${localDate(planned.before)}? This can’t be undone.`
              : `No ${target} that old`}
          </p>
          {#if planned.count}
            <button class="danger" disabled={busy} onclick={() => action(() => prune(true))}>
              <Trash2 size={16} />Delete
            </button>
          {/if}
          <button class="secondary" onclick={() => (planned = undefined)}>
            {planned.count ? 'Cancel' : 'OK'}
          </button>
        </div>
      {/if}
    </section>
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

{#snippet range(
  s: Schema['SensorConfig'],
  kind: 'temp' | 'humidity',
  title: string,
  min: number,
  max: number,
  step: string,
)}
  <div class="range" role="group" aria-label={title}>
    <span>{title}</span>
    {#each ['min', 'max'] as const as end}
      {@const field = `${kind}_${end}` as const}
      <input
        type="number"
        {min}
        {max}
        {step}
        placeholder={end === 'min' ? 'Min' : 'Max'}
        aria-label={`${end === 'min' ? 'Minimum' : 'Maximum'} ${kind === 'temp' ? 'temperature' : 'humidity'} ${s.mac}`}
        value={s[field] ?? ''}
        oninput={(e) => (s[field] = parseOptionalBound(e.currentTarget.value.trim()))}
      />
    {/each}
  </div>
{/snippet}

<style>
  .settings-fieldset {
    min-inline-size: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }
  [role='tabpanel'] {
    display: grid;
    gap: 14px;
  }
  [role='tabpanel'][hidden] {
    display: none;
  }
  .heading {
    flex-wrap: nowrap;
  }
  .recording h2 {
    margin-bottom: 14px;
    font-size: 16px;
  }
  .tabs {
    overflow-x: auto;
    scrollbar-width: none;
  }
  .tab-sep {
    flex-shrink: 0;
    align-self: center;
    width: 1px;
    height: 16px;
    background: var(--grid);
  }
  .site-badge {
    display: inline-block;
    margin-left: 6px;
    padding: 1px 6px;
    border-radius: 999px;
    border: 1px solid var(--accent);
    color: var(--ink);
    font-size: 11px;
    font-weight: 560;
    vertical-align: middle;
  }
  .data-tools {
    margin-top: 14px;
  }
  .data-tools[hidden] {
    display: none;
  }
  .save {
    margin-top: 14px;
  }
  .sensors {
    padding: 14px 18px 6px;
  }
  .filter {
    min-height: 36px;
    padding-block: 5px;
    margin-bottom: 12px;
    font-size: 13px;
  }
  .sensor-item {
    display: grid;
    grid-template-columns: auto minmax(120px, 1fr) 76px 178px auto;
    align-items: center;
    gap: 10px 12px;
    padding: 9px 0;
    border-top: 1px solid var(--grid);
  }
  .sensor-dot {
    width: 9px;
    height: 9px;
    border-radius: 50%;
  }
  .sensor-item select,
  .sensor-item input {
    width: 100%;
    min-height: 38px;
    padding-block: 7px;
  }
  .name:not(:focus, :hover) {
    border-color: transparent;
    background-color: transparent;
  }
  .name {
    font-weight: 540;
    text-overflow: ellipsis;
  }
  .seen {
    color: var(--muted);
    font-size: 13px;
    text-align: right;
    white-space: nowrap;
  }
  .online {
    color: var(--green);
  }
  .offline {
    color: var(--danger);
  }
  .icon[aria-expanded='true'] :global(svg) {
    transform: rotate(180deg);
  }
  .editor {
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 14px 16px;
    padding: 14px 16px 10px;
    margin-bottom: 6px;
    background: var(--bg);
    border-radius: 6px;
  }
  .wide {
    grid-column: 1 / -1;
  }
  .range {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
    align-content: start;
    font-size: 13px;
    font-weight: 550;
  }
  .range span {
    grid-column: span 2;
  }
  .foot {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 8px;
    font-size: 13px;
    color: var(--muted);
  }
  .foot span {
    margin-right: auto;
    overflow-wrap: anywhere;
  }
  .foot .link {
    min-height: 36px;
    padding: 0 6px;
  }
  .gateways {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .gateways li {
    display: grid;
    grid-template-columns: minmax(140px, 1fr) minmax(0, auto) minmax(0, auto) auto;
    align-items: center;
    gap: 2px 14px;
    padding: 6px 0;
    border-bottom: 1px solid var(--grid);
  }
  .mac {
    color: var(--muted);
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .gateway summary {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    border-top: 1px solid var(--grid);
    cursor: pointer;
    list-style: none;
  }
  .gateway summary::-webkit-details-marker {
    display: none;
  }
  .gateway strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .gateway span {
    color: var(--muted);
    font-size: 13px;
  }
  .gateway:not([open]) summary :global(svg) {
    transform: rotate(-90deg);
  }
  .gateway-add {
    display: flex;
    gap: 10px;
    max-width: 420px;
  }
  .gateway-add input {
    flex: 1;
  }
  .prune,
  .confirm {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
  }
  .prune {
    padding-top: 16px;
    border-top: 1px solid var(--grid);
  }
  .prune input {
    width: 92px;
  }
  .confirm p {
    width: 100%;
    color: var(--ink);
  }
  @media (max-width: 900px) {
    .editor {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 760px) {
    .sensors {
      padding: 12px 12px 4px;
    }
    .sensor-item {
      grid-template-columns: auto minmax(0, 1.2fr) minmax(0, 1fr) 44px;
      gap: 6px 8px;
    }
    .sensor-item > .name {
      grid-column: 2;
      min-height: 44px;
    }
    .sensor-item > select {
      grid-row: 2;
      grid-column: 1 / 5;
      min-height: 44px;
    }
    .sensor-item > .icon {
      grid-row: 1;
      grid-column: 4;
    }
    .editor {
      padding: 12px 10px;
    }
  }
  @media (max-width: 560px) {
    .gateways li {
      grid-template-columns: minmax(0, 1fr) auto auto;
      padding-bottom: 10px;
    }
    .gateways .mac {
      grid-row: 2;
      grid-column: 1 / -1;
      padding-left: 14px;
    }
    .heading {
      gap: 4px;
    }
    .tabs {
      gap: 11px;
    }
    .tabs button {
      font-size: 14px;
    }
    .range {
      grid-column: 1 / -1;
    }
  }
</style>
