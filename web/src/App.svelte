<script lang="ts">
  import { onMount } from 'svelte'
  import {
    LayoutGrid,
    ChartSpline,
    Settings2,
    Sun,
    Moon,
    PanelLeftClose,
    PanelLeftOpen,
    Radio,
    RefreshCw,
    FlaskConical,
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
  import Acceleration from './Acceleration.svelte'
  import Card from './Card.svelte'
  import Chart from './Chart.svelte'
  import Settings from './Settings.svelte'
  import Analysis from './Analysis.svelte'
  const pages = [
    { url: '/', name: 'Overview', icon: LayoutGrid },
    { url: '/explore', name: 'Explore', icon: ChartSpline },
    { url: '/settings', name: 'Settings', icon: Settings2 },
  ]
  const current = () =>
    location.pathname === '/explore'
      ? 1
      : ['/settings', '/supersecretadmin'].includes(location.pathname)
        ? 2
        : 0
  let page = $state(current())
  let focus = $state('')
  let dark = $state(true)
  let collapsed = $state(false)
  let connected = $state(false)
  let error = $state('')
  let overview = $state<Schema['Overview']>()
  let now = $state(nowSeconds())
  let demo = $state(false)
  let demoVisible = $derived(demo && page !== 2)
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
    if (index === 0) inactive = false
    focus = mac
    page = index
    history.pushState({}, '', pages[index].url)
    window.scrollTo(0, 0)
  }
  let queue = Promise.resolve()
  let queued = false
  function refresh() {
    if (queued) return queue
    queued = true
    queue = queue.then(async () => {
      queued = false
      try {
        overview = await api<Schema['Overview']>('/api/overview')
        now = overview.now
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
      focus = ''
    }
    window.addEventListener('popstate', back)
    return () => {
      stream.close()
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

<svelte:head><title>{pages[page].name} · Ruuvi Dash</title></svelte:head>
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
      {#each pages as p, i}
        <a
          href={p.url}
          class:active={page === i}
          aria-label={p.name}
          title={p.name}
          aria-current={page === i ? 'page' : undefined}
          onclick={(e) => {
            e.preventDefault()
            go(i)
          }}
        >
          <p.icon size={18} /><span>{p.name}</span>
        </a>
      {/each}
    </nav>
    {#if directory.length && (page !== 2 || !demo)}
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
    {#if page === 2}
      {#if overview}
        <Settings
          {overview}
          {refresh}
          {now}
          openHistory={(mac) => {
            demo = false
            go(1, mac)
          }}
        />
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
          />{/if}
      </div>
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
            />
            {#if !page}<Acceleration {sensors} {now} stale={overview.stale} />{/if}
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
</style>
