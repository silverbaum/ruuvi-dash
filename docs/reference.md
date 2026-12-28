# Reference

How the numbers in Ruuvi Dash are worked out, and what a meter file must contain.

## Gateways and inactive sensors

When at least two gateways are present (with visible sensors for signed-out visitors), a gateway switcher appears at the top of **Overview**, **Explore**, **Analysis**, **Settings → Sensors** and **Settings → Energy**. Each gateway acts as its own site with separate sensors, automatic picks, energy settings, weather forecast, meter imports, thermal models, **About this place** description and saved reports. Single-gateway setups hide the switcher.

Name gateways under **Settings → Gateways**. Unnamed gateways keep a stable number even as other gateways are added or removed. Names are as public as sensor names, and addresses appear only in Settings. **Gateways**, **AI** and **Data** apply server-wide.

A sensor belongs to the gateway that reports it. If several gateways hear the same sensor, it stays with one until that gateway has missed it for the offline time (at least 10 minutes). When a sensor moves to another gateway, its automatic pick and any manual energy selection on the old gateway are cleared. After an upgrade with several gateways, sensors are assigned as their next readings arrive.

Sensors left unassigned by such an upgrade, or set aside because an earlier build had removed their gateway, are listed under **Settings → Sensors → Waiting for next reading** until a configured gateway reports them. A sensor set aside by an earlier removal is shown again when it reports. A retired sensor that never reports again stays out of Overview, History and Explore. Its readings remain in the database and in backups.

The switcher controls which readings the browser displays. Public Overview, History and Explore APIs include visible sensors across all configured sites. Upload authorization is shared across gateways. Anyone who can upload can claim another allowed gateway's address. Keep sites that require separate access controls on separate deployments.

**Removing a gateway** takes effect when you save. Download a backup under **Settings → Data** first. Removal deletes the site's description, its current sensors and all their readings, its saved reports and any reports using those sensors, including mixed reports. It also deletes energy settings, weather forecasts, meter imports, meter readings and models. Shared spot prices and station observations remain. Adding the same address creates a new site with a new number. If you remove every gateway, the next valid upload pairs automatically.

**Saved analysis** stays with its original site when a sensor moves. Its charts can still use the recorded sensors and report period. The Analysis switcher keeps the original site available for History even when its last sensor moves. Hiding a contributing sensor hides the report. An analysis in progress can still incur a charge after you switch sites. **Settings → Data → Legacy reports** holds reports that could not be assigned to one site during migration. These are separate from site History and Compare. Administrators can list them with `GET /api/analysis/reports?legacy=true`.

A sensor is offline after the time set under **Settings → Data**, and inactive after 7 days by default. **Hide inactive sensors on Overview** leaves those out, except ones set to **Always show**. Explore always keeps their history.

## Events in Explore

- **Temperature drop**: at least 2 °C within 10 minutes.
- **Humidity rise**: at least 10 percentage points within 10 minutes.
- **Turned**: the tag moved at least 25° between two readings taken near rest.
- **Movement**: acceleration outside 0.8–1.2 g.
- **No readings**: a gap longer than **Offline after** in Settings.

Repeats of the same event from the same tag within 5 minutes count as one.

## Charts in Analysis

A correlation shows that two things change together, not that one causes the other. Overnight cooling also depends on outdoor weather, heating schedules and ventilation. Each reading covers the time until the next one, up to **Offline after**.

## Meter files

One row per 15-minute or hourly interval. The header row must be within the first 25 rows. Column order doesn't matter and names are matched without regard to case.

```csv
Alkuaika;Kulutus (kWh);Spot (c/kWh)
5.1.2026 0:00;3,21;12,5
5.1.2026 1:00;2,94;8,0
```

- **Start time (required)**: Header such as `Start`, `Start time`, `Alkuaika`, `Aika`, `Time`, `Timestamp`, `Date` or `Pvm`. Values like `2026-01-05T00:00:00Z` or `2026-01-05 00:00+02:00` are exact. Without an offset, `2026-01-05 00:00` or `5.1.2026 0:00` is read as Finnish local time. The repeated October hour must appear twice, in order.
- **Consumption (required)**: kWh in the interval. Header containing `kWh`, `Consumption`, `Kulutus` or `Määrä`, or named `Energy`, `Quantity`, `Value` or `Amount`. Decimal comma or point. Blank rows are skipped; negative values are rejected.
- **End time**: Optional, e.g. `End` or `Loppuaika`. Otherwise the interval length is inferred from the start times.
- **Spot price**: Optional, in c/kWh including VAT. Header containing `Spot`, or named `Price` or `Hinta`. Used only for hours the price feed doesn't cover.
- **File**: CSV separated by semicolons, commas or tabs, or the first sheet of an XLSX workbook (Excel date cells work). Up to 5 MiB; duplicate start times are rejected.

## Energy

Names match **Settings → Energy** and the energy panels in Overview.

- **Base load** (kW): Power used regardless of weather: fridge, ventilation, standby devices, water heating at rest.
- **Heat loss, UA** (W/K): How much heating power the building loses per degree of difference between inside and outside. ×0.024 gives kWh a day per °C. A lower value means a better-insulated building.
- **UA below X °C** (W/K): An optional steeper heat loss below a set outdoor temperature, for example when a heat pump loses efficiency in hard frost. Only kept if it clearly improves predictions.
- **Solar aperture** (m²): Heating the sun does for free, as the area that would collect it: kW of heat per kW/m² of sunlight, estimated from how much sunlight reaches your latitude on each day of the year. It explains why less heating is needed per degree in spring and summer than in the dark months.
- **Occupancy load** (kW): Extra power when someone is there beyond the warmer indoor temperature, e.g. sauna or hot water.
- **Heat capacity, C** (kWh/K): Energy needed to warm the whole building, structures and furniture included, by 1 °C. A building with more stored heat cools down more slowly when heating stops.
- **Time constant, τ** (h): How fast the building cools with heating off: τ = C ÷ UA. After τ hours without heat, about 63% of the gap between indoor and outdoor temperature has closed. A larger τ allows longer coasting.
- **τ from cool-downs** (h): A second estimate from indoor temperature drops lasting at least three hours in cold weather. We subtract metered heating and sunlight from heat loss to find the energy released by the building. If it disagrees with the model by more than 40%, heating advice is hidden because the model's τ cannot be trusted yet.
- **Outdoor lag** (h): How many hours it takes for an outdoor temperature change to show up in heating demand, because walls absorb and release heat slowly.
- **CV(RMSE)** (%): We compare totals with the meter on the last fifth of days, held back from training and selection. CV(RMSE) divides the root mean square error by average use. A 20% weekly error means a typical miss of about a fifth of an average week.
- **CV(RMSE), forecast**: The typical forecast miss on the test days. The model list shows the weekly figure. Uses observed outdoor temperatures as a perfect weather forecast, plus sunlight and target temperatures. On cold days with indoor data, we simulate a planned stay using only whether the daily mean was above the midpoint of the two targets. Other days assume an empty home. Weather misses and changes of plan can increase error.
- **CV(RMSE), measured temps**: Uses measured indoor temperatures and the energy stored or released as the building warmed or cooled. Without indoor readings, the model uses the away target. Both error figures use the same test days.
- **80% forecast error** (%): The share of the forecast it missed by on 8 in 10 test days or seven-day totals.
- **Measured temperatures**: On days averaging below 5 °C outdoors, we look for two common indoor temperatures. The cooler group suggests the away target and the warmer one the home target. Summer sun can warm an empty home. Stays use local dates, including both endpoints.
- **Price source**: Elering and porssisahko.net are spot feeds shared by all sites in the bidding area, including disabled sites and sites added later. On upgrade, the previously polled source becomes the shared preference. Changing it affects future polls. After three failures the poller tries the other feed. The timing strip shows the actual source for each quarter, which may differ from the preference for cached or fallback prices. **Fixed price** is per site: enter the all-in price you pay in c/kWh including VAT. It needs no feed or spot tariff fields, and meter data uses the same fixed price.
- **Automatic sensors** are checked on startup and every six hours. Changes to sensor names or visibility trigger a fresh check when saved. New sensors, moves and station changes are detected at the next poll. Names come first. *Bedroom* or *Olohuone* counts as indoor and *Outside* or *Piha* as outdoor, unless the readings clearly disagree. Fridges, freezers, saunas, garages and greenhouses are left out. A sensor without a telling name needs a week of readings. It counts as outdoor only if it matches the FMI station, and as indoor only if it stayed steady at room temperature through at least five days when it was below 5 °C outside, because an unheated garage looks like a room in summer. Anything unclear is not used. Picks are saved per gateway and reconsidered only when a sensor is renamed, hidden or moved to another gateway, or when its last three days no longer fit. If a gateway's outdoor sensor goes away or sends nothing for three days, another suitable sensor on that gateway takes over. An indoor sensor taken outside in warm weather may go unnoticed. Hidden sensors are never picked automatically. After a change, fit the model again.
- **FMI station ID**: The station's numeric identifier selects a specific observation site. Otherwise we choose the nearest reporting station. For missing outdoor readings, the fit adjusts station data by the average sensor difference at that hour of day.
- **Next 7 days**: Includes today. Each day adds up quarter-hour estimates from the FMI weather forecast in local time. Days without a forecast stay empty rather than guessing. Costs marked ~ fill unpublished prices with the past 30 days' average price, weighted by your metered use once at least a week of it is priced, otherwise by the model's estimated use, otherwise the plain average of at least a week of prices, and failing all of those the current price. Prices tend to rise in cold spells, so actual costs can be higher. A day already covered by meter data shows the metered total without a range, and only the forecast days widen the week's range.
- **Forecast range**: A scenario range, not a measured probability. It combines the model's own error, the share of the forecast it missed by on 8 in 10 test days or seven-day totals, with a weather forecast miss that grows from about ±2.5 °C tomorrow to ±6 °C six days ahead, from FMI's published next-day accuracy and measured errors of weather models further ahead. The model's error was measured with the weather that actually happened, and nobody has checked how often the combined range holds. Weather misses are added up across the week because a forecast that is too mild usually stays too mild. Price uncertainty is not included. Without a fitted model there is no range and no 7-day estimate.
- **Month and season**: We average station temperatures by calendar date over the years in which the station reported most of that day, so with one year of records this simply replays that winter. The range adds the weekly model error to an assumed ±20% for a colder or milder winter. It is a modelled scenario, not a forecast.
- **1 °C lower saves**: We replay the last year's weather at each target and again one degree cooler, counting only heating saved. Indoor readings on cold days tell away from occupied hours, so hours without one are left out, and the split is only shown when at least 9 in 10 hours of the year have one. Euro figures use the last 12 months' average price weighted by your electricity use, including configured charges, and appear once meter data covers at least 330 of those days.
- **Your timing**: What the hours you used electricity in cost, compared with using the same amount evenly through each day, at your all-in prices including transfer and tax, scaled to a year from the days seen. Within €10 a year counts as about even. We use complete priced days in the past year, and show nothing until there are at least 14.
- **Your spot price**: Your spot price weighted by when you used electricity, next to the plain average over the same hours. If yours is lower, you used more when it was cheap. Not shown for fixed-price contracts.
- **Per degree day**: Metered use divided by degree days: how far outdoors was below indoors, in °C × days, over the hours with an outdoor reading (17 °C stands in for indoors without indoor readings). It compares heating need across periods with different weather.
- **R²**: Share of the day-to-day variation in consumption the model explains, from 0 to 1, across all fitted days. 0.9 means 90% is explained by temperatures, sun and occupancy.
- **Residuals and outliers** (kWh/d): A residual is actual minus predicted consumption for a day. σ is their standard deviation over all fitted days and z = residual ÷ σ. Days with |z| > 3 are flagged: guests, a sauna evening, a wood stove or a fault the model cannot see.
- **Test days**: The most recent days kept aside for testing. The charts show the final fit on all days. Only the error scores use predictions made before that final fit.
