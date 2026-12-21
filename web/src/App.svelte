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
    sensorGroups,
    palette,
    nowSeconds,
    localTime,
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
  let overviewInsight = $state<Schema['Insight'] | undefined>(undefined)
  let overviewAnalysisOpen = $state(false)
  let studioReport = $state<Schema['Insight'] | undefined>(undefined)
  let studioReportExpired = $state(false)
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
  let groups = $derived(
    overview ? sensorGroups(allSensors, now, overview) : { recent: [], inactive: [] },
  )
  let inactive = $state(false)
  let available = $state.raw<Set<string>>(new Set())
  let showingInactive = $derived(page === 0 && inactive && groups.inactive.length > 0)
  let sensors = $derived(showingInactive ? groups.inactive : groups.recent)
  let directory = $derived(page === 1 ? allSensors.filter((s) => available.has(s.mac)) : sensors)
  $effect(() => {
    if (!groups.inactive.length) inactive = false
  })
  let sessionChannel: BroadcastChannel | undefined
  let resetting = false
  function resetSession() {
    if (resetting) return
    resetting = true
    overview = undefined
    energy = null
    overviewInsight = undefined
    overviewAnalysisOpen = false
    studioReport = undefined
    studioReportExpired = false
    analyzeDraft = null
    deepLink = null
    location.reload()
  }
  function onLogout() {
    sessionChannel?.postMessage('logout')
    resetSession()
  }
  function switchTab(event: KeyboardEvent) {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    inactive = event.key === 'End' || (event.key !== 'Home' && !inactive)
    const tabs = event.currentTarget as HTMLElement
    tabs.querySelectorAll('button')[Number(inactive)].focus()
  }
  let end = $derived(demo ? now : (overview?.now ?? now))
  let live = $derived(
    sensors.filter((s) => s.latest && now - s.latest.time <= (overview?.stale ?? 600)).length,
  )
  let latest = $derived(Math.max(0, ...sensors.map((s) => s.latest?.time ?? 0)))
  function go(index: number, mac = '') {
    if (index === 2 && !signedIn) {
      index = 3
    }
    if (index === 0) inactive = false
    if (index !== 1) deepLink = null
    focus = mac
    page = index
    history.pushState({}, '', allPages[index].url)
    window.scrollTo(0, 0)
  }
  function openFindingInExplore(target: ExploreDeepLink) {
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
    analyzeDraft = d
    go(2)
  }
  let queue = Promise.resolve()
  let queued = false
  function refresh() {
    if (queued) return queue
    queued = true
    queue = queue.then(async () => {
      queued = false
      try {
        const snapshot = api<Schema['EnergySnapshot']>('/api/energy').catch(() => null)
        const ov = await api<Schema['Overview']>('/api/overview')
        if (resetting) return
        if (signedIn && ov.csrf !== overview?.csrf) return resetSession()
        if (Boolean(ov.csrf) !== signedIn) energy = null
        overview = ov
        now = overview.now
        const en = await snapshot
        if (en && !resetting) energy = ov.csrf || en.publicVisible ? en : null
        error = ''
      } catch (e) {
        error = (e as Error).message
      }
    })
    return queue
  }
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
      page = current()
      if (page === 0 && overviewInsight) overviewAnalysisOpen = true
      if (page !== 1) deepLink = null
      focus = ''
    }
    window.addEventListener('popstate', back)
    return () => {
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
          <button title={'Show history for ' + label(sensor)} onclick={() => go(1, sensor.mac)}>
            <i style:background={palette[sensor.position % palette.length]}></i>
            <span>
              {label(sensor)}
              {#if sensor.name}<small>{sensor.mac}</small>{/if}
            </span>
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
    {#if page === 3}
      {#if overview}
        <Settings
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
            {overview}
            sensors={allSensors}
            {now}
            {demo}
            bind:draft={analyzeDraft}
            bind:activeReport={studioReport}
            bind:activeReportExpired={studioReportExpired}
            onViewExplore={openFindingInExplore}
            onGoSettings={() => go(3)}
          />
        {:else}
          <div class="heading">
            <div>
              <h1>Analysis</h1>
              <p>Sign in as an administrator to open the analysis workspace.</p>
            </div>
          </div>
          <div class="empty panel">
            <Sparkles size={28} />
            <h2>Sign in required</h2>
            {#if overview.enabled}
              <p>
                Analysis, saved reports, and sensor context are only available to signed-in
                administrators.
              </p>
              <button class="primary" onclick={() => go(3)}>Sign in under Settings</button>
            {:else}
              <p>Set <code>RUUVIDASH_PASSWORD</code> on the server to enable administrator sign-in.</p>
            {/if}
          </div>
        {/if}
      {:else if !error}
        <p>Fetching readings…</p>
      {/if}
    {:else}
      <div class="heading">
        <div>
          {#if !page && groups.inactive.length}
            <h1 class="sr-only">Overview</h1>
            <div
              class="sensor-tabs"
              role="tablist"
              tabindex="-1"
              aria-label="Overview"
              onkeydown={switchTab}
            >
              <button
                role="tab"
                id="recent"
                aria-controls="overview-panel"
                tabindex={showingInactive ? -1 : 0}
                aria-selected={!showingInactive}
                onclick={() => (inactive = false)}
              >
                Live readings
              </button>
              <button
                role="tab"
                id="inactive"
                aria-controls="overview-panel"
                tabindex={showingInactive ? 0 : -1}
                aria-selected={showingInactive}
                onclick={() => (inactive = true)}
              >
                Inactive sensors <span>{groups.inactive.length}</span>
              </button>
            </div>
          {:else}
            <h1>{page === 1 ? 'Explore' : demo ? 'Overview' : 'Live readings'}</h1>
          {/if}
          <p>
            {#if demo}<FlaskConical size={14} /> Demo data
              <button
                class="link"
                onclick={() => {
                  demo = false
                  focus = ''
                }}
              >
                Exit demo
              </button>
            {:else if showingInactive}Select a tag to see its last day of readings.
            {:else if sensors.length}{live} of {sensors.length} sensors online
              {#if latest}<span>Updated {localTime(latest)}</span>{/if}{/if}
          </p>
        </div>
        {#if !page && !showingInactive && overview?.enabled && !demo}<Analysis
            csrf={overview.csrf}
            available={overview.ai}
            bind:insight={overviewInsight}
            bind:open={overviewAnalysisOpen}
            onViewExplore={openFindingInExplore}
            onOpenStudio={signedIn ? () => go(2) : undefined}
          />{/if}
      </div>
      {#if page === 1 && deepLink}
        <div class="notice finding-banner">
          <span>
            Investigating finding: <strong>{deepLink.title}</strong>
            {#if deepLink.occurrences && deepLink.occurrences > 1}
              <small> · Representative example ({deepLink.occurrences} occurrences)</small>
            {/if}
          </span>
          <button type="button" class="link" onclick={returnFromExplore}>
            <ArrowLeft size={15} />Back to analysis
          </button>
        </div>
      {/if}
      {#if !overview}
        {#if !error}<p>Fetching readings…</p>{/if}
      {:else if !allSensors.length}
        <Waiting preview={() => (demo = true)} />
      {:else}
        <div
          id="overview-panel"
          role={!page && groups.inactive.length ? 'tabpanel' : undefined}
          aria-labelledby={!page && groups.inactive.length
            ? showingInactive
              ? 'inactive'
              : 'recent'
            : undefined}
        >
          {#if !page && !sensors.length}
            <div class="empty panel">
              <h2>No recent readings</h2>
              <p>Open Explore to see earlier readings or check all tags in Settings.</p>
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
              stale={overview.stale}
              {sparks}
              sensors={page === 1 ? allSensors : sensors}
              bind:available
              inactive={showingInactive}
              {focus}
              {demo}
              {end}
              explore={page === 1}
              expand={() => go(1)}
              deepLink={page === 1 ? deepLink : null}
              canAnalyze={signedIn}
              onAnalyzeRange={startAnalyzeFromExplore}
            />
            {#if !page}
              <Acceleration {sensors} {now} stale={overview.stale} />
              {#if !showingInactive && activeEnergy}
                <div class="panel electricity">
                  <BurnRate energy={activeEnergy} {now} />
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
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
  .sensor-tabs {
    display: flex;
    align-items: baseline;
    gap: clamp(14px, 2vw, 28px);
  }
  .sensor-tabs button {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 42px;
    font:
      600 20px 'Manrope Variable',
      sans-serif;
    letter-spacing: -0.035em;
    color: var(--muted);
    border-bottom: 2px solid transparent;
  }
  .sensor-tabs button[aria-selected='true'] {
    color: var(--ink);
    border-color: var(--accent);
  }
  .sensor-tabs span {
    color: var(--muted);
    font:
      500 13px 'Inter Variable',
      sans-serif;
  }
  @media (max-width: 720px) {
    .heading:has(.sensor-tabs) {
      display: block;
    }
    .heading:has(.sensor-tabs) :global(.ai) {
      position: static;
      margin-top: 10px;
    }
    .sensor-tabs button {
      font-size: clamp(15px, 4.4vw, 18px);
    }
  }
  .electricity {
    margin: 24px 0 14px;
  }
</style>
