<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Play, Pause, StepBack, StepForward } from '@lucide/svelte'
  import { frameTime, label, type Sensor } from './data'
  import { getTrack, type Tracks, type Incident } from './explore'
  import Acceleration from './Acceleration.svelte'
  let {
    active,
    tracks,
    selected,
    playbackTime,
    pin,
    movePlayback,
  }: {
    active: Sensor[]
    tracks: Tracks
    selected: Incident | null
    playbackTime: number | null
    pin: (time: number) => void
    movePlayback: (time: number | null) => void
  } = $props()
  let available = $derived(active.filter((s) => getTrack(tracks, s)?.frames.length))
  let choice = $state('')
  let sensor = $derived(available.find((s) => s.mac === choice) ?? available[0])
  let current = $derived(sensor ? getTrack(tracks, sensor)!.frames : [])
  let snapshot = $state.raw<{ mac: string; frames: typeof current; index: number }>()
  let pinned = $derived(
    snapshot &&
      snapshot.mac === sensor?.mac &&
      snapshot.frames[snapshot.index].time === playbackTime &&
      !selected
      ? snapshot
      : null,
  )
  let frames = $derived(pinned?.frames ?? current)
  let index = $derived.by(() => {
    if (pinned) return pinned.index
    if (playbackTime == null) return frames.length - 1
    const after = frames.findIndex((f) => f.time >= playbackTime)
    if (after < 0) return frames.length - 1
    if (after === 0 || frames[after].time - playbackTime < playbackTime - frames[after - 1].time)
      return after
    return after - 1
  })
  let frame = $derived(frames[index])
  let playing = $state(false)
  let speed = $state(250)
  function seek(i: number, update = pin) {
    const next = frames[i]
    if (!next) return
    snapshot = { mac: sensor.mac, frames, index: i }
    update(next.time)
  }
  $effect(() => {
    if (selected && getTrack(tracks, selected.sensor)?.frames.length) choice = selected.sensor.mac
  })
  $effect(() => {
    if (!playing) return
    if (!frame || index >= frames.length - 1 || selected) {
      playing = false
      return
    }
    const timer = setTimeout(() => seek(index + 1, movePlayback), speed)
    return () => clearTimeout(timer)
  })
</script>

{#if sensor && frame}
  {@const latest = { ...frame, acceleration: Math.hypot(frame.accelX, frame.accelY, frame.accelZ) }}
  <Acceleration sensors={[{ ...sensor, latest }]} now={frame.time} stale={0} {playing}>
    {#snippet playback()}
      <div class="panel player">
        <div class="player-title">
          <select
            aria-label="Playback sensor"
            value={sensor.mac}
            onchange={(e) => {
              playing = false
              snapshot = undefined
              choice = e.currentTarget.value
              movePlayback(playbackTime)
            }}
          >
            {#each available as s}<option value={s.mac}>{label(s)}</option>{/each}
          </select>
          <strong>{frameTime(frame.time)}</strong>
          <small>{index + 1} / {frames.length}</small>
          <button
            class="link"
            disabled={playbackTime == null}
            onclick={() => {
              playing = false
              snapshot = undefined
              movePlayback(null)
            }}
          >
            Latest frame
          </button>
        </div>
        <div class="transport">
          <button
            class="icon"
            aria-label="Previous frame"
            disabled={index === 0}
            onclick={() => {
              playing = false
              seek(index - 1)
            }}
          >
            <StepBack size={17} />
          </button>
          <button
            class="icon play"
            aria-label={playing ? 'Pause playback' : 'Play history'}
            disabled={frames.length < 2}
            onclick={() => {
              if (!playing) seek(index === frames.length - 1 ? 0 : index)
              playing = !playing
            }}
          >
            {#if playing}<Pause size={18} />{:else}<Play size={18} />{/if}
          </button>
          <button
            class="icon"
            aria-label="Next frame"
            disabled={index === frames.length - 1}
            onclick={() => {
              playing = false
              seek(index + 1)
            }}
          >
            <StepForward size={17} />
          </button>
          <input
            type="range"
            min="0"
            max={frames.length - 1}
            value={index}
            aria-label="Historical frame"
            aria-valuetext={frameTime(frame.time)}
            oninput={(e) => {
              playing = false
              seek(e.currentTarget.valueAsNumber)
            }}
          />
          <select aria-label="Playback speed" bind:value={speed}>
            <option value={1000}>1 fps</option><option value={250}>4 fps</option><option value={100}>
              10 fps
            </option>
          </select>
        </div>
        <p class="offset">
          {#if playbackTime != null && playbackTime !== frame.time}
            Nearest frame · {Math.abs(frame.time - playbackTime)} s {frame.time < playbackTime
              ? 'earlier'
              : 'later'}
          {/if}
        </p>
      </div>
    {/snippet}
  </Acceleration>
{:else}
  <div class="empty">
    <h2>Acceleration playback</h2>
    <p>No complete three-axis readings for these sensors in this range.</p>
  </div>
{/if}

<style>
  .player {
    padding: 12px 16px;
    margin-bottom: 12px;
  }
  .player-title,
  .transport {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .player-title .link {
    font-size: 13px;
    min-height: 32px;
    margin-left: 4px;
  }
  .transport {
    margin-top: 7px;
  }
  select {
    max-width: 100%;
    text-overflow: ellipsis;
  }
  .player-title select {
    margin-right: auto;
    max-width: min(100%, 285px);
  }
  strong {
    min-width: 22ch;
    font-weight: 500;
    font-size: 13px;
  }
  .player-title small {
    min-width: 10ch;
    text-align: right;
  }
  small,
  p {
    color: var(--muted);
    font-size: 12px;
  }
  .offset {
    min-height: 1lh;
  }
  .play {
    color: var(--accent);
    background: var(--tint);
  }
  input {
    accent-color: var(--accent);
    cursor: pointer;
    padding: 0;
    flex: 1;
  }
  .empty {
    margin-top: 24px;
  }
  .empty p {
    margin-top: 6px;
  }
  @media (max-width: 720px) {
    .transport input {
      order: -1;
      flex: 1 0 100%;
      width: 100%;
    }
    .transport select {
      margin-left: auto;
    }
    .player-title select {
      width: 100%;
      max-width: none;
    }
  }
</style>
