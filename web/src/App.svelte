<script lang="ts">
  import { onMount } from 'svelte'
  import {
    LayoutGrid,
    ChartSpline,
    Sparkles,
    Settings2,
    Sun,
    Moon,
    PanelLeftClose,
    PanelLeftOpen,
    Radio,
    RefreshCw,
    FlaskConical,
    ArrowLeft,
  } from '@lucide/svelte'
  import Waiting from './Waiting.svelte'
  import {
    api,
    label,
    preview,
    shownSensors,
    gatewayName,
    palette,
    nowSeconds,
    type Schema,
    type Series,
  } from './data'
  import type { AnalyzeDraft, ExploreDeepLink } from './analysis'
  import Acceleration from './Acceleration.svelte'
  import EnergyForecast from './EnergyForecast.svelte'
  import BurnRate from './BurnRate.svelte'
  import Card from './Card.svelte'
  import Chart from './Chart.svelte'
  import Settings from './Settings.svelte'
  import TimingStrip from './TimingStrip.svelte'
  import Analysis from './Analysis.svelte'
  import AnalysisPage from './AnalysisPage.svelte'
  import { demoEnergy } from './energy'
  const allPages = [
    { url: '/', name: 'Overview', icon: LayoutGrid },
    { url: '/explore', name: 'Explore', icon: ChartSpline },
    { url: '/analysis', name: 'Analysis', icon: Sparkles },
    { url: '/settings', name: 'Settings', icon: Settings2 },
  ]
  const current = () =>
    location.pathname === '/explore'
      ? 1
      : location.pathname === '/analysis'
        ? 2
        : ['/settings', '/supersecretadmin'].includes(location.pathname)
          ? 3
          : 0
  let page = $state(current())
  let focus = $state('')
  let deepLink = $state<ExploreDeepLink | null>(null)
  let analyzeDraft = $state<AnalyzeDraft | null>(null)
  let siteKey = $state(Symbol())
  let overviewInsight = $state<Schema['Insight'] | undefined>(undefined)
  let overviewAnalysisOpen = $state(false)
  let studioReport = $state<Schema['Insight'] | undefined>(undefined)
  let studioReportExpired = $state(false)
  let studioReportVersion = $state(0)
  let studioRunning = $state(false)
  let studioError = $state('')
  let dark = $state(true)
  let collapsed = $state(false)
  let connected = $state(false)
  let error = $state('')
  let overview = $state<Schema['Overview']>()
  let energy = $state<Schema['EnergySnapshot'] | null>(null)
  let signedIn = $derived(Boolean(overview?.csrf))
  let visibleNav = $derived(
    allPages.map((item, index) => ({ ...item, index })).filter((item) => item.index !== 2 || signedIn),
  )
  let now = $state(nowSeconds())
  let demo = $state(false)
  let demoVisible = $derived(demo && page !== 3)
  let activeEnergy = $derived(demo ? demoEnergy(now) : energy?.enabled ? energy : null)
  let sparks = $state<Series>({})
  let data = $derived(demo ? preview(now - 86400, now, 'temperature') : null)
  let allSensors = $derived(data?.sensors ?? overview?.sensors ?? [])
  let shown = $derived(overview ? shownSensors(allSensors, now, overview) : [])

  type SettingsTab = 'sensors' | 'energy' | 'gateways' | 'ai' | 'data'
  let settingsTab = $state<SettingsTab>(location.hash === '#tariff' ? 'energy' : 'sensors')
  let settingsDirty = $state(false)
  let settingsRef = $state<ReturnType<typeof Settings>>()
  let settingsBusy = $derived(page === 3 && settingsRef?.isBusy())
  let adminGateways = $state<Schema['GatewayStatus'][]>([])
  let storedGateway = $state<number | null>(null)

  let availableGateways = $derived.by(() => {
    if (demo) return []
    const visible = overview?.gateways ?? []
    const configured = (signedIn && overview?.configuredGateways) || visible
    if (page === 2) return configured
    // A finding opened from an empty site keeps that site selected.
    if (page === 1 && deepLink) {
      return configured.filter((g) => g.id === storedGateway || visible.some((v) => v.id === g.id))
    }
    if (page === 3 && signedIn && adminGateways.length) {
      return adminGateways.map((g) => ({ id: g.id, name: g.name }))
    }
    return visible
  })
  let switcherGateways = $derived(availableGateways.length > 1 ? availableGateways : [])
  let activeGateway = $derived(
    availableGateways.find((g) => g.id === storedGateway) ??
      availableGateways.find((g) => g.id === overview?.gateways[0]?.id) ??
      availableGateways[0] ??
      null,
  )
  let activeGatewayId = $derived(activeGateway?.id ?? null)
  let showSiteSwitcher = $derived(
    switcherGateways.length > 1 &&
      !demo &&
      (page === 0 ||
        page === 1 ||
        (page === 2 && signedIn) ||
        (page === 3 && signedIn && (settingsTab === 'sensors' || settingsTab === 'energy'))),
  )
  let siteAllSensors = $derived(
    demo ? allSensors : allSensors.filter((s) => s.gateway === activeGatewayId),
  )
  // A finding can refer to a sensor that has since moved to another site.
  let exploreSensors = $derived(
    deepLink
      ? allSensors.filter((s) => siteAllSensors.includes(s) || deepLink!.sensors.includes(s.mac))
      : siteAllSensors,
  )
  let siteShown = $derived(demo ? shown : shown.filter((s) => s.gateway === activeGatewayId))
  let available = $state.raw<Set<string>>(new Set())
  let sensors = $derived(page === 1 ? exploreSensors : siteShown)
  let directory = $derived(page === 1 ? exploreSensors.filter((s) => available.has(s.mac)) : siteShown)
  let sessionChannel: BroadcastChannel | undefined
  let resetting = false
  function resetSession() {
    if (resetting) return
    resetting = true
    overview = undefined
    energy = null
    adminGateways = []
    clearSiteState()
    location.reload()
  }
  function onLogout() {
    sessionChannel?.postMessage('logout')
    resetSession()
  }
  function selectGateway(id: number): boolean {
    if (settingsBusy) return false
    if (id === activeGatewayId) return true
    if (page === 3 && settingsDirty) {
      if (!window.confirm('Discard unsaved changes?')) return false
      settingsRef?.discard()
    }
    storedGateway = id
    try {
      localStorage.setItem('ruuvi-gateway', String(id))
    } catch {}
    return true
  }
  function clearSiteState() {
    siteKey = Symbol()
    overviewInsight = undefined
    overviewAnalysisOpen = false
    studioReport = undefined
    studioReportExpired = false
    studioRunning = false
    studioError = ''
    analyzeDraft = null
    deepLink = null
    focus = ''
  }
  function switchSiteTab(event: KeyboardEvent) {
    const last = switcherGateways.length - 1
    const at = switcherGateways.findIndex((g) => g.id === activeGatewayId)
    const next = {
      ArrowLeft: at > 0 ? at - 1 : last,
      ArrowRight: at === last ? 0 : at + 1,
      Home: 0,
      End: last,
    }[event.key]
    if (next == null) return
    event.preventDefault()
    if (!selectGateway(switcherGateways[next].id)) return
    const tabs = event.currentTarget as HTMLElement
    tabs.querySelectorAll('button')[next]?.focus()
  }
  let end = $derived(demo ? now : (overview?.now ?? now))
  function go(index: number, mac = '') {
    if (index === 2 && !signedIn) {
      index = 3
    }
    if (index !== 1) deepLink = null
    if (index === 3 && page !== 3) {
      settingsTab = location.hash === '#tariff' ? 'energy' : 'sensors'
    }
    focus = mac
    page = index
    history.pushState({}, '', allPages[index].url)
    window.scrollTo(0, 0)
  }
  function openFindingInExplore(target: ExploreDeepLink) {
    storedGateway = activeGatewayId
    focus = ''
    deepLink = target
    page = 1
    history.pushState({ fromAnalysis: target.returnTo }, '', '/explore')
    window.scrollTo(0, 0)
  }
  function returnFromExplore() {
    const dest = deepLink?.returnTo === 'overview' || !signedIn ? 0 : 2
    deepLink = null
    page = dest
    if (dest === 0) overviewAnalysisOpen = true
    history.pushState({}, '', allPages[dest].url)
    window.scrollTo(0, 0)
  }
  function startAnalyzeFromExplore(d: AnalyzeDraft) {
    if (!signedIn) return
    // History can also select empty sites. Keep the one the range came from.
    storedGateway = activeGatewayId
    analyzeDraft = d
    go(2)
  }
  function energyUrl(gwId: number | null) {
    return gwId != null ? '/api/energy?gateway=' + gwId : '/api/energy'
  }
  let energySeq = 0
  let energyController: AbortController | undefined
  async function loadOverviewEnergy(ov: Schema['Overview'], gwId: number | null) {
    energyController?.abort()
    const controller = new AbortController()
    energyController = controller
    const seq = ++energySeq
    try {
      const en = await api<Schema['EnergySnapshot']>(energyUrl(gwId), undefined, '', controller.signal)
      if (resetting || controller.signal.aborted || seq !== energySeq) return
      energy = ov.csrf || en.publicVisible ? en : null
    } catch {
      if (resetting || controller.signal.aborted || seq !== energySeq) return
      energy = null
    }
  }
  let queue = Promise.resolve()
  let queued: Promise<void> | undefined
  function refresh() {
    if (queued) return queued
    queued = queue.then(async () => {
      queued = undefined
      const ov = await api<Schema['Overview']>('/api/overview')
      if (resetting) return
      if (signedIn && ov.csrf !== overview?.csrf) return resetSession()
      if (Boolean(ov.csrf) !== signedIn) energy = null
      overview = ov
      now = overview.now
      const ovGw = ov.gateways.find((g) => g.id === storedGateway)?.id ?? ov.gateways[0]?.id ?? null
      await loadOverviewEnergy(ov, ovGw)
      error = ''
    })
    // Keep the queue running after failure while callers can still await the original result.
    queue = queued.catch((e) => {
      error = e.message
    })
    return queued
  }
  let previousSite: number | null | undefined
  $effect.pre(() => {
    const site = activeGatewayId
    if (previousSite !== undefined && previousSite !== site) clearSiteState()
    previousSite = site
  })
  let lastOverviewEnergyGw: number | null | undefined = undefined
  $effect(() => {
    const ov = overview
    const ovGw = ov
      ? (ov.gateways.find((g) => g.id === storedGateway)?.id ?? ov.gateways[0]?.id ?? null)
      : null
    if (!ov || demo) return
    if (lastOverviewEnergyGw !== undefined && ovGw !== lastOverviewEnergyGw) {
      energy = null
      void loadOverviewEnergy(ov, ovGw)
    }
    lastOverviewEnergyGw = ovGw
  })
  $effect(() => {
    const next = overview
    if (demo || page !== 0 || !next?.sensors.length) return
    const controller = new AbortController()
    api<Series>(
      '/api/history?metric=temperature&start=' + (next.now - 86400) + '&end=' + next.now,
      undefined,
      '',
      controller.signal,
    )
      .then((data) => {
        if (!controller.signal.aborted) sparks = data
      })
      .catch((e) => {
        if (!controller.signal.aborted) error = e.message
      })
    return () => controller.abort()
  })
  onMount(() => {
    try {
      dark = localStorage.getItem('ruuvi-theme') !== 'light'
      collapsed = localStorage.getItem('ruuvi-rail') === 'collapsed'
      const savedGw = Number(localStorage.getItem('ruuvi-gateway'))
      if (Number.isInteger(savedGw) && savedGw > 0) storedGateway = savedGw
    } catch {}
    refresh()
    if ('BroadcastChannel' in window) {
      sessionChannel = new BroadcastChannel('ruuvi-session')
      sessionChannel.onmessage = (event) => {
        if (event.data === 'logout') resetSession()
      }
    }
    const restore = (event: PageTransitionEvent) => {
      if (event.persisted) resetSession()
    }
    window.addEventListener('pageshow', restore)
    let stream: EventSource
    function connect() {
      stream?.close()
      stream = new EventSource('/api/events')
      stream.onmessage = () => {
        connected = true
        refresh()
      }
      stream.onerror = () => {
        connected = false
      }
    }
    function disconnect() {
      stream.close()
      connected = false
    }
    connect()
    window.addEventListener('offline', disconnect)
    window.addEventListener('online', connect)
    const timer = setInterval(() => {
      now = nowSeconds()
      if (navigator.onLine && (!connected || !overview || now - overview.now >= 60)) {
        if (stream.readyState === EventSource.CLOSED) connect()
        refresh()
      }
    }, 15000)
    const back = () => {
      const next = current()
      if (next === 3 && page !== 3) {
        settingsTab = location.hash === '#tariff' ? 'energy' : 'sensors'
      }
      page = next
      if (page === 0 && overviewInsight) overviewAnalysisOpen = true
      if (page !== 1) deepLink = null
      focus = ''
    }
    window.addEventListener('popstate', back)
    return () => {
      energyController?.abort()
      stream.close()
      sessionChannel?.close()
      window.removeEventListener('pageshow', restore)
      window.removeEventListener('offline', disconnect)
      window.removeEventListener('online', connect)
      clearInterval(timer)
      window.removeEventListener('popstate', back)
    }
  })
  $effect(() => {
    document.documentElement.dataset.theme = dark ? 'dark' : 'light'
    document
      .querySelector('meta[name=theme-color]')
      ?.setAttribute('content', dark ? '#0e1412' : '#f4f4ed')
    try {
      localStorage.setItem('ruuvi-theme', dark ? 'dark' : 'light')
      localStorage.setItem('ruuvi-rail', collapsed ? 'collapsed' : 'open')
    } catch {}
  })
</script>

<svelte:head><title>{allPages[page].name} · Ruuvi Dash</title></svelte:head>
<div class="shell" class:collapsed>
  <header class="rail">
    <a
      class="brand"
      href="/"
      aria-label="Ruuvi Dash home"
      onclick={(e) => {
        e.preventDefault()
        go(0)
      }}
    >
      <Radio size={31} strokeWidth={1.7} />
      <span>Ruuvi Dash</span>
    </a>
    <nav aria-label="Main">
      {#each visibleNav as p}
        <a
          href={p.url}
          class:active={page === p.index}
          aria-label={p.name}
          title={p.name}
          aria-current={page === p.index ? 'page' : undefined}
          onclick={(e) => {
            e.preventDefault()
            go(p.index)
          }}
        >
          <p.icon size={18} /><span>{p.name}</span>
        </a>
      {/each}
    </nav>
    {#if directory.length && (page !== 3 || !demo)}
      <div class="directory">
        <h2>{demo ? 'Demo sensors' : 'Sensors'}</h2>
        {#each directory as sensor (sensor.mac)}
          <button title={sensor.mac} onclick={() => go(1, sensor.mac)}>
            <i style:background={palette[sensor.position % palette.length]}></i>
            <span>{label(sensor)}</span>
          </button>
        {/each}
      </div>
    {/if}
    <div class="tools">
      <span
        class="status"
        class:offline={!connected && !demoVisible}
        class:simulated={demoVisible}
        title={demoVisible
          ? 'Generated demo readings'
          : connected
            ? 'Live stream connected'
            : 'Connecting to server'}
      >
        <i class="dot"></i><span>{demoVisible ? 'Demo' : connected ? 'Live' : 'Connecting'}</span>
      </span>
      <button
        class="icon"
        aria-label="Toggle color theme"
        title={dark ? 'Use light theme' : 'Use dark theme'}
        onclick={() => (dark = !dark)}
      >
        {#if dark}<Sun size={18} />{:else}<Moon size={18} />{/if}
      </button>
      <button
        class="icon collapse"
        aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
        title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
        onclick={() => (collapsed = !collapsed)}
      >
        {#if collapsed}<PanelLeftOpen size={18} />{:else}<PanelLeftClose size={18} />{/if}
      </button>
    </div>
  </header>
  <main>
    {#if error}<div class="notice error" role="alert">
        {error}<button class="link" onclick={refresh}><RefreshCw size={15} />Retry</button>
      </div>{/if}
    {#if showSiteSwitcher}
      <div class="site-bar">
        <div
          class="site-tabs"
          role="tablist"
          tabindex="-1"
          aria-label="Gateways"
          onkeydown={switchSiteTab}
        >
          {#each switcherGateways as g (g.id)}
            <button
              type="button"
              role="tab"
              id={'gateway-' + g.id}
              disabled={settingsBusy}
              tabindex={g.id === activeGatewayId ? 0 : -1}
              aria-selected={g.id === activeGatewayId}
              onclick={() => selectGateway(g.id)}
            >
              {gatewayName(g.name, g.id)}
            </button>
          {/each}
        </div>
      </div>
    {/if}
    {#if page === 3}
      {#if overview}
        <Settings
          bind:this={settingsRef}
          bind:tab={settingsTab}
          bind:dirty={settingsDirty}
          gatewayId={activeGatewayId}
          onGateways={(gws) => (adminGateways = gws)}
          {onLogout}
          {overview}
          {refresh}
          {now}
          openHistory={(mac) => {
            demo = false
            go(1, mac)
          }}
        />
      {/if}
    {:else if page === 2}
      {#if overview}
        {#if signedIn}
          <AnalysisPage
            {siteKey}
            {overview}
            sensors={siteAllSensors}
            gatewayId={activeGatewayId}
            {now}
            {demo}
            bind:draft={analyzeDraft}
            bind:activeReport={studioReport}
            bind:activeReportExpired={studioReportExpired}
            bind:reportVersion={studioReportVersion}
            bind:running={studioRunning}
            bind:runError={studioError}
            onViewExplore={openFindingInExplore}
            onGoSettings={() => go(3)}
          />
        {:else}
          <div class="heading"><h1>Analysis</h1></div>
          <div class="empty panel">
            <h2>Sign in required</h2>
            {#if overview.enabled}
              <button class="primary" onclick={() => go(3)}>Sign in under Settings</button>
            {:else}
              <p>Set <code>RUUVIDASH_PASSWORD</code> on the server first.</p>
            {/if}
          </div>
        {/if}
      {:else if !error}
        <p>Loading…</p>
      {/if}
    {:else}
      <div class="heading">
        <div>
          <h1>{allPages[page].name}</h1>
          {#if demo}
            <p>
              <FlaskConical size={14} /> Demo data
              <button
                class="link"
                onclick={() => {
                  demo = false
                  focus = ''
                }}
              >
                Exit demo
              </button>
            </p>
          {/if}
        </div>
        {#if !page && overview?.enabled && overview.ai && !demo}<Analysis
            {siteKey}
            csrf={overview?.csrf ?? ''}
            gatewayId={activeGatewayId}
            bind:insight={overviewInsight}
            bind:open={overviewAnalysisOpen}
            onViewExplore={openFindingInExplore}
            onOpenStudio={signedIn ? () => go(2) : undefined}
          />{/if}
      </div>
      {#if page === 1 && deepLink}
        <div class="notice finding-banner">
          <span>
            {deepLink.title}
            {#if deepLink.occurrences && deepLink.occurrences > 1}
              <small>· one of {deepLink.occurrences}</small>
            {/if}
          </span>
          <button type="button" class="link" onclick={returnFromExplore}>
            <ArrowLeft size={15} />Back to analysis
          </button>
        </div>
      {/if}
      {#if !overview}
        {#if !error}<p>Loading…</p>{/if}
      {:else if !allSensors.length}
        <Waiting preview={() => (demo = true)} />
      {:else}
        <div
          id="overview-panel"
          role={!page && showSiteSwitcher ? 'tabpanel' : undefined}
          aria-labelledby={!page && showSiteSwitcher ? 'gateway-' + activeGatewayId : undefined}
        >
          {#if !page && !sensors.length}
            <div class="empty panel">
              <h2>No recent readings</h2>
              <button class="secondary" onclick={() => go(1)}>Explore history</button>
            </div>
          {:else}
            {#if !page}
              <div class="cards">
                {#each sensors as sensor (sensor.mac)}
                  <Card
                    {sensor}
                    {now}
                    stale={overview.stale}
                    color={palette[sensor.position % palette.length]}
                    values={data?.series[sensor.mac] ??
                      (Object.hasOwn(sparks, sensor.mac) ? sparks[sensor.mac] : [])}
                    open={() => go(1, sensor.mac)}
                  />
                {/each}
              </div>
            {/if}
            <Chart
              {sparks}
              {sensors}
              bind:available
              {focus}
              {demo}
              {end}
              explore={page === 1}
              expand={() => go(1)}
              deepLink={page === 1 ? deepLink : null}
              canAnalyze={signedIn && exploreSensors.length === siteAllSensors.length}
              onAnalyzeRange={startAnalyzeFromExplore}
            />
            {#if !page}
              <Acceleration {sensors} {now} stale={overview.stale} />
              {#if activeEnergy}
                <div class="panel electricity">
                  <BurnRate energy={activeEnergy} />
                  <EnergyForecast energy={activeEnergy} />
                </div>
                <TimingStrip energy={activeEnergy} />
              {/if}
            {/if}
          {/if}
        </div>
      {/if}
    {/if}
  </main>
</div>

<style>
  .site-bar {
    margin: -6px 0 18px;
    border-bottom: 1px solid var(--grid);
  }
  .site-tabs {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    overflow-x: auto;
    scrollbar-width: none;
    padding-bottom: 10px;
  }
  .site-tabs button {
    flex-shrink: 0;
    max-width: 240px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-height: 36px;
    padding: 6px 14px;
    border-radius: 999px;
    border: 1px solid var(--grid);
    background: transparent;
    color: var(--muted);
    font:
      560 14px 'Inter Variable',
      sans-serif;
  }
  .site-tabs button:hover {
    color: var(--ink);
    border-color: var(--line);
  }
  .site-tabs button[aria-selected='true'] {
    color: var(--ink);
    background: var(--surface);
    border-color: var(--accent);
  }
  .electricity {
    margin: 24px 0 14px;
  }
</style>
