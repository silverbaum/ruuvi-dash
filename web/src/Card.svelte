<script lang="ts">
  import { age, label, spark, format, type Bucket, type Sensor } from './data'
  let {
    sensor,
    values,
    color,
    now,
    stale,
    open,
  }: { sensor: Sensor; values: Bucket[]; color: string; now: number; stale: number; open: () => void } =
    $props()
  let p = $derived(sensor.latest)
  let late = $derived(!p || now - p.time > stale)
  let delta = $derived(p && values.length > 1 ? p.temperature - values[0].temperature : null)
  let path = $derived(spark(values))
</script>

<button
  class="card panel"
  class:offline={late}
  style:--series={color}
  onclick={open}
  aria-label={'Explore ' + label(sensor)}
  title={sensor.mac}
>
  <span class="card-head">
    <strong>{label(sensor)}</strong>
    <span class="age" class:late><i class="dot"></i>{p ? age(p.time, now) : 'No data'}</span>
  </span>
  <span class="value-row">
    <span class="value">
      {p ? format(p.temperature, 'temperature') : '—'}<span class="unit">°C</span>
    </span>
    {#if delta !== null}<span class="delta" title="Change since the first reading in the last 24 hours">
        {Math.abs(delta) < 0.05 ? '' : delta > 0 ? '+' : '−'}{Math.abs(delta).toFixed(1)}°
      </span>{/if}
  </span>
  <svg class="spark" viewBox="-2 0 264 54" preserveAspectRatio="none" aria-hidden="true">
    {#if path}
      <path
        d={path}
        fill="none"
        stroke={color}
        stroke-linejoin="round"
        stroke-width="1.8"
        vector-effect="non-scaling-stroke"
      />
    {:else}<path d="M0 26 H260" stroke={color} stroke-dasharray="4 4" />{/if}
  </svg>
  <span class="card-foot">
    <span><small>Humidity</small>{p ? p.humidity.toFixed(1) : '—'}<span class="unit">%</span></span>
    <span>
      <small>Dew point</small>{p?.dewPoint != null ? format(p.dewPoint, 'dewPoint') : '—'}<span
        class="unit"
      >
        °C
      </span>
    </span>
    <span><small>Pressure</small>{p ? p.pressure.toFixed(2) : '—'}<span class="unit">kPa</span></span>
  </span>
</button>

<style>
  .card {
    display: block;
    align-content: start;
    min-width: 0;
    text-align: left;
    overflow: hidden;
    padding: 17px 19px 16px;
    box-shadow: inset 3px 0 var(--series);
    container-type: inline-size;
  }
  .card.offline:not(:hover, :focus-visible) {
    box-shadow: inset 3px 0 color-mix(in srgb, var(--series) 45%, transparent);
    background: color-mix(in srgb, var(--paper) 60%, var(--bg));
  }
  .offline .value-row,
  .offline .card-foot {
    color: var(--muted);
  }
  .card:hover {
    background: var(--raised);
    border-color: color-mix(in srgb, var(--series) 45%, var(--line));
  }
  .card-head,
  .value-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    min-width: 0;
  }
  .card-head strong {
    font-weight: 560;
    font-size: 15px;
    letter-spacing: -0.02em;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .age {
    color: var(--muted);
    display: flex;
    align-items: center;
    font-size: 11px;
    gap: 6px;
    white-space: nowrap;
  }
  .age .dot {
    width: 5px;
    height: 5px;
  }
  .late .dot {
    background: var(--danger);
  }
  .late {
    color: var(--danger);
  }
  .value-row {
    margin: 15px 0 6px;
    align-items: baseline;
  }
  .value {
    font-size: clamp(30px, 20cqi, 48px);
    font-weight: 440;
    letter-spacing: -0.056em;
    line-height: 1.05;
  }
  .unit {
    color: var(--muted);
    font-size: 0.77em;
    margin-left: 0.28em;
    letter-spacing: 0;
    font-weight: 420;
  }
  .value .unit {
    font-size: 0.46em;
    vertical-align: top;
    line-height: 1.6;
  }
  .delta {
    font-size: 13px;
    color: var(--series);
    font-weight: 500;
    white-space: nowrap;
  }
  .spark {
    width: 100%;
    height: 44px;
    display: block;
    margin: 4px 0 10px;
  }
  .card-foot {
    display: grid;
    grid-template-columns: 1fr 1fr 1.13fr;
    gap: 4px;
    border-top: 1px solid var(--grid);
    padding-top: 12px;
    font-size: clamp(13px, 7cqi, 16px);
    font-weight: 480;
    letter-spacing: -0.03em;
  }
  small {
    display: block;
    color: var(--muted);
    font-size: 12px;
    letter-spacing: 0;
    margin-bottom: 1px;
  }
  @container (max-width:212px) {
    .card-foot {
      grid-template-columns: 1fr;
      gap: 2px;
    }
    .card-foot > span {
      display: flex;
      align-items: baseline;
    }
    small {
      font-size: 11px;
      margin-right: auto;
    }
  }
  @container (max-width:183px) {
    .card-head {
      align-items: flex-start;
      flex-direction: column;
      gap: 2px;
    }
    .card-head strong {
      max-width: 100%;
      font-size: 14px;
    }
    .value-row {
      margin: 9px 0 2px;
    }
    .spark {
      height: 32px;
      margin: 2px 0 7px;
    }
    .delta {
      font-size: 11px;
    }
  }
  @container (max-width:140px) {
    .delta {
      display: none;
    }
    .card-foot {
      padding-top: 7px;
      font-size: 12px;
    }
    .unit {
      margin-left: 2px;
    }
  }
  @container (max-width:124px) {
    .card-foot {
      font-size: 11px;
    }
    small {
      font-size: 10px;
    }
  }
  @media (max-width: 720px) {
    .card {
      padding: 12px 10px 11px 13px;
    }
  }
</style>
