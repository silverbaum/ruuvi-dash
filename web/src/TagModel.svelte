<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { degree, type Vec } from './orientation'
  let { normal, x, y }: { normal: Vec; x: Vec; y: Vec } = $props()
  const id = $props.id()
  let front = $derived(normal[2] >= 0)
  let depth = $derived(Math.abs(normal[2]))
  let length = $derived(Math.hypot(normal[0], normal[1]))
  let angle = $derived(Math.atan2(normal[0], -normal[1]) / degree + (front ? 0 : 180))
  const face = $derived([
    x[0],
    x[1],
    -y[0],
    -y[1],
    (front ? 22 : -22) * normal[0],
    (front ? 22 : -22) * normal[1],
  ])
  // Project the curved wall between two circular rims along the cylinder axis.
  function wall(from: number, to: number, radius: number) {
    const near = from * length,
      far = to * length,
      ry = radius * depth
    return `M${-radius} ${near} V${far} a${radius} ${ry} 0 0 0 ${2 * radius} 0 V${near} a${radius} ${ry} 0 0 1 ${-2 * radius} 0 Z`
  }
</script>

<defs>
  <linearGradient id={id + '-wall'}>
    <stop stop-color="#63716f" />
    <stop offset=".08" stop-color="#acb9b4" />
    <stop offset=".28" stop-color="#d0d9d4" />
    <stop offset=".6" stop-color="#a1b0ab" />
    <stop offset=".91" stop-color="#6b7977" />
    <stop offset="1" stop-color="#93a39f" />
  </linearGradient>
  <linearGradient id={id + '-face'} x1="0" x2="0.8" y1="0" y2="1">
    <stop stop-color="#ffffff" />
    <stop offset="1" stop-color="#c5d3cf" />
  </linearGradient>
</defs>

<g transform={'rotate(' + angle + ')'}>
  <path d={wall(-22, 22, 78)} fill={'url(#' + id + '-wall)'} stroke="#71817b" stroke-width=".8" />
  <path d={wall(-5, -1, 78.2)} fill="#4a5955" />
  <path d={wall(-1, 1, 78.2)} fill="#effbf6" opacity=".58" />
  <path d={wall(17, 21, 78)} fill="#263832" opacity=".22" />
  <ellipse
    cy={-22 * length}
    rx="78"
    ry={78 * depth}
    fill="#becbc6"
    stroke="#f8ffff"
    stroke-width="1.5"
  />
</g>
<g transform={'matrix(' + face.join(' ') + ')'}>
  <circle r="75" fill={'url(#' + id + '-face)'} stroke="#98aaa4" />
  <circle r="69" fill="none" stroke="#a8b8b2" />
  {#if front}
    <circle r="61" fill="none" stroke="#64736f" stroke-dasharray="2 6" stroke-width="5" />
    <circle r="48" stroke="#fff" fill="none" stroke-width="2" />
    <circle r="47" fill="#e1ebe7" stroke="#a4b1ad" />
    <g stroke="#667b74" stroke-width="3.5" fill="none" stroke-linecap="round">
      <path
        d="M-19-19a27 27 0 0 0 0 38m38-38a27 27 0 0 1 0 38M-11-11a16 16 0 0 0 0 22m22-22a16 16 0 0 1 0 22"
      />
      <circle r="2" fill="#667b74" />
    </g>
  {:else}
    <circle r="57" fill="#adbdb7" stroke="#fff" stroke-width="2" />
    <circle r="54" fill="#c6d3ce" stroke="#91a49d" />
    <path d="M-16 0H16" stroke="#70867f" stroke-width="5" stroke-linecap="round" />
  {/if}
</g>
