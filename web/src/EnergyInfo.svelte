<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  // Same values as weatherErrorC and winterSpread in outlook.go.
  const weatherErrorC = { tomorrow: 2.5, sixDays: 6 }
  const winterSpreadPct = 20
</script>

<div id="energy-info" class="info" role="region" aria-label="About these estimates">
  <section>
    <h3>How it works</h3>
    <p>
      Power now is calculated, not measured. It adds your home’s always-on use to the heat needed to keep
      it warm: the colder it is outside, the more heat is lost. Sunlight lowers the figure and being home
      raises it.
    </p>
    <p>
      To teach it your home, import meter data and fit the model in Settings. Until then it uses a
      starting estimate, marked “Rough estimate”.
    </p>
  </section>
  <section>
    <h3>Data</h3>
    <dl>
      <dt>Temperature</dt>
      <dd>Your sensors. An FMI weather station fills in for the outdoor one if FMI is on.</dd>
      <dt>Weather</dt>
      <dd>The FMI forecast. Without it, today is assumed to stay as cold as now.</dd>
      <dt>Price</dt>
      <dd>
        Spot price for each 15 minutes, plus the margin, transfer and tax in Settings. A fixed-price
        contract uses the fixed c/kWh set for that site.
      </dd>
      <dt>Meter</dt>
      <dd>
        Your imported electricity use. It teaches the calculation. A fully metered day shows the metered
        total.
      </dd>
      <dt>Typical cost</dt>
      <dd>Today compared with the past 30 days.</dd>
    </dl>
  </section>
  <section>
    <h3>Limits</h3>
    <ul>
      <li>
        It can’t see single appliances. A sauna, car charging, guests or a wood stove can throw it off.
      </li>
      <li>Sunlight is the average for the date, not today’s clouds.</li>
      <li>Coming days assume the home and away temperatures in Settings.</li>
      <li>
        Daily ranges combine past error with a weather miss of about ±{weatherErrorC.tomorrow}&nbsp;°C
        tomorrow, growing to ±{weatherErrorC.sixDays}&nbsp;°C six days ahead. How often they hold hasn’t
        been measured.
      </li>
      <li>Prices are known about a day ahead. Later days use an average, marked ~.</li>
      <li>
        Month and season figures assume average weather, with ±{winterSpreadPct}% for a colder or milder
        winter.
      </li>
    </ul>
  </section>
</div>

<style>
  .info {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 270px), 1fr));
    gap: 18px 28px;
    padding: 16px 18px;
    background: var(--bg);
    border-radius: 6px;
    font-size: 13px;
    line-height: 1.5;
    color: var(--muted);
  }
  h3 {
    margin-bottom: 8px;
    font-size: 14px;
    color: var(--ink);
  }
  p + p {
    margin-top: 8px;
  }
  dl,
  ul {
    margin: 0;
    padding: 0;
  }
  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px 12px;
  }
  dt {
    color: var(--ink);
  }
  dd {
    margin: 0;
  }
  ul {
    display: grid;
    gap: 6px;
    padding-left: 16px;
  }
</style>
