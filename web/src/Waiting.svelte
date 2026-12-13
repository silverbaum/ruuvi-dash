<script lang="ts">
  import { Check, Copy, ChartSpline } from '@lucide/svelte'
  let { preview }: { preview: () => void } = $props()
  const endpoint = location.origin + '/request'
  let copied = $state(false)
  let failed = $state(false)
  async function copy() {
    try {
      await navigator.clipboard.writeText(endpoint)
      copied = true
      failed = false
      setTimeout(() => (copied = false), 2500)
    } catch {
      failed = true
    }
  }
</script>

<section class="waiting panel">
  <div class="setup">
    <h2>Waiting for sensors</h2>
    <p>Set your Ruuvi Gateway to send decoded readings to this address.</p>
    <button class="endpoint" onclick={copy} aria-label="Copy gateway address">
      <span>{endpoint}</span>{#if copied}<Check size={17} />{:else}<Copy size={17} />{/if}
    </button>
    <span role="status">
      {copied ? 'Address copied' : failed ? 'Select the address above to copy it manually.' : ''}
    </span>
    <button class="primary" onclick={preview}><ChartSpline size={18} />View demo</button>
  </div>
  <svg class="signal" viewBox="-235 -208 470 416" aria-hidden="true" fill="none">
    <defs>
      <linearGradient id="face" x1="0" x2="0.7" y1="0" y2="1">
        <stop stop-color="var(--raised)" /><stop offset="1" stop-color="var(--paper)" />
      </linearGradient>
      <pattern id="dots" width="16" height="16" patternUnits="userSpaceOnUse">
        <circle cx=".9" cy=".9" r=".9" fill="var(--muted)" opacity=".34" />
      </pattern>
    </defs>
    <rect x="-260" y="-220" width="520" height="440" fill="url(#dots)" />
    {#each [104, 138, 178, 224] as radius}
      <circle r={radius} stroke="var(--muted)" opacity=".22" />
    {/each}
    {#each [0, 90, 180, 270] as rotation}
      <path
        transform={'rotate(' + rotation + ')'}
        d="M0 -189V-123M0 -112V-94"
        stroke="var(--muted)"
        opacity=".52"
      />
    {/each}
    {#each [0, 1, 2, 3] as i}
      <g transform={'rotate(' + [35, 138, 231, 304][i] + ')'}>
        <circle cy={-138 - (i % 2) * 40} r="9" fill={'var(--s' + i + ')'} opacity=".13" />
        <circle cy={-138 - (i % 2) * 40} r="3.5" fill={'var(--s' + i + ')'} />
      </g>
    {/each}
    <circle r="82" stroke="var(--muted)" fill="url(#face)" />
    <circle r="76" stroke="var(--muted)" opacity=".5" />
    <circle r="63" stroke="var(--muted)" opacity=".6" stroke-dasharray="1 5.6" stroke-width="4" />
    <circle r="49" fill="var(--bg)" stroke="var(--line)" />
    <g stroke="var(--accent)" stroke-linecap="round" stroke-width="3.5">
      <path
        d="M-19-20a28 28 0 0 0 0 40m38-40a28 28 0 0 1 0 40M-11-12a16.5 16.5 0 0 0 0 24m22-24a16.5 16.5 0 0 1 0 24"
      />
      <circle r="3" fill="var(--accent)" />
    </g>
  </svg>
</section>

<style>
  .waiting {
    position: relative;
    overflow: hidden;
    padding: clamp(28px, 5vw, 84px);
    display: grid;
    grid-template-columns: 55% 1fr;
    align-items: center;
    min-height: 410px;
    background: var(--paper);
  }
  .signal {
    position: absolute;
    height: 112%;
    max-width: 57%;
    right: 0;
    top: -6%;
    mask-image: radial-gradient(ellipse, black 43%, transparent 73%);
  }
  .setup {
    max-width: 405px;
    z-index: 1;
    min-width: 0;
  }
  h2 {
    font-size: clamp(23px, 2.4vw, 31px);
  }
  p {
    margin: 12px 0 22px;
    max-width: 38ch;
    line-height: 1.6;
  }
  .endpoint {
    display: flex;
    width: 100%;
    justify-content: space-between;
    align-items: center;
    gap: 14px;
    padding: 12px 15px;
    border: 1px solid var(--line);
    border-radius: 5px;
    color: var(--muted);
    background: var(--bg);
    text-align: left;
  }
  .endpoint:hover {
    color: var(--accent);
  }
  .endpoint span {
    font-size: 13px;
    color: var(--ink);
    overflow-wrap: anywhere;
    user-select: all;
  }
  [role='status'] {
    display: block;
    min-height: 31px;
    color: var(--green);
    font-size: 12px;
    padding-top: 4px;
  }
  @media (max-width: 720px) {
    .waiting {
      display: flex;
      flex-direction: column-reverse;
      padding: 0 20px 28px;
    }
    .setup {
      width: 100%;
    }
    .signal {
      position: static;
      width: 100%;
      height: 205px;
      max-width: none;
    }
    .primary {
      width: 100%;
    }
  }
</style>
