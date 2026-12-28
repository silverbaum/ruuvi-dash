// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"math"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type energyDay struct {
	Start     int64    `json:"start"`
	KWh       *float64 `json:"kWh"`
	Low       *float64 `json:"low"`
	High      *float64 `json:"high"`
	Euro      *float64 `json:"euro"`
	EuroLow   *float64 `json:"euroLow"`
	EuroHigh  *float64 `json:"euroHigh"`
	Estimated bool     `json:"estimated"`
	Measured  bool     `json:"measured"`
}

type projection struct {
	KWh   float64 `json:"kWh"`
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	Years int     `json:"years"`
	End   int64   `json:"end"`
}
type energyOutlook struct {
	Days         []energyDay `json:"days"`
	WeekKWh      *float64    `json:"weekKWh"`
	WeekLow      *float64    `json:"weekLow"`
	WeekHigh     *float64    `json:"weekHigh"`
	WeekEuro     *float64    `json:"weekEuro"`
	WeekEuroLow  *float64    `json:"weekEuroLow"`
	WeekEuroHigh *float64    `json:"weekEuroHigh"`
	WeekDays     int         `json:"weekDays"`
	ExpectedC    *float64    `json:"expectedC"`
	PriceBasis   string      `json:"priceBasis"`
	Month        *projection `json:"month"`
	Season       *projection `json:"season"`
}
type energyTips struct {
	YearPrice   *float64 `json:"yearPrice"`
	AwayKWh     *float64 `json:"awayKWh"`
	HomeKWh     *float64 `json:"homeKWh"`
	TimingEuro  float64  `json:"timingEuro"`
	SaunaEuro   float64  `json:"saunaEuro"`
	PreheatEuro float64  `json:"preheatEuro"`
	Days        int      `json:"days"`
}

func targetForDate(cfg db.EnergyConfig, stays []plannedStay, day time.Time) (float64, float64) {
	key := day.In(helsinkiLoc).Format(time.DateOnly)
	for _, s := range stays {
		if s.Start <= key && key <= s.End {
			return cfg.OccupiedTempC, 1
		}
	}
	if cfg.ForecastOccupancy == "occupied" {
		return cfg.OccupiedTempC, 1
	}
	return cfg.UnoccupiedTempC, 0
}

type meterQuarter struct {
	start       int64
	kwh         float64
	spotC, allC float64
	priced      bool
}

// meterQuarters spreads a reading evenly over its quarters and prices each from the
// feed, or from the file's spot column (c/kWh incl. VAT) where the feed has no price.
func meterQuarters(r db.MeterReading, prices []db.SpotPrice, cfg db.EnergyConfig) []meterQuarter {
	n := (r.End - r.Start) / 900
	out := make([]meterQuarter, 0, n)
	if cfg.FixedPriceC.Valid {
		for q := r.Start; q < r.End; q += 900 {
			fixed := cfg.FixedPriceC.Float64
			out = append(out, meterQuarter{start: q, kwh: r.Kwh / float64(n), spotC: fixed, allC: fixed, priced: true})
		}
		return out
	}
	for q := r.Start; q < r.End; q += 900 {
		mq := meterQuarter{start: q, kwh: r.Kwh / float64(n)}
		if p, ok := lookupSpotPrice(prices, q); ok {
			b := computePriceBreakdown(q, p.EurMwh, cfg)
			mq.spotC, mq.allC, mq.priced = b.SpotInclC, b.AllInC, true
		} else if r.SpotC.Valid {
			mq.spotC = r.SpotC.Float64
			mq.allC = mq.spotC + cfg.MarginC + cfg.TaxC + transferRate(q, cfg.TransferDayC, cfg.TransferNightC)
			mq.priced = true
		}
		out = append(out, mq)
	}
	return out
}

// intervalAllInC averages the all-in price over the quarters of [start, end).
func intervalAllInC(prices []db.SpotPrice, start, end int64, cfg db.EnergyConfig) (float64, bool) {
	if cfg.FixedPriceC.Valid {
		if end <= start {
			return 0, false
		}
		return cfg.FixedPriceC.Float64, true
	}
	var sum float64
	var n int
	for q := start; q < end; q += 900 {
		p, ok := lookupSpotPrice(prices, q)
		if !ok {
			return 0, false
		}
		sum += computePriceBreakdown(q, p.EurMwh, cfg).AllInC
		n++
	}
	return sum / float64(n), n > 0
}

const (
	minTipDays  = 14
	minYearDays = 330
)

// A recent average needs a week of priced quarters before it stands in for future prices.
const minRecentQuarters = 7 * 96

func cheapestAverage(p []float64, n int) float64 {
	best := math.Inf(1)
	var sum float64
	for i, v := range p {
		sum += v
		if i >= n {
			sum -= p[i-n]
		}
		if i >= n-1 {
			best = min(best, sum/float64(n))
		}
	}
	return best
}

// Reprice the same daily energy evenly within each complete local day.
// The difference isolates within-day timing from high-use days and seasons.
func timingHistory(cfg db.EnergyConfig, meters []db.MeterReading, prices []db.SpotPrice, today time.Time) (energyTips, *float64) {
	var tips energyTips
	var energy, flatCost, totalCost, recentCost, recentKWh float64
	var recentQuarters int
	recent := today.AddDate(0, 0, -30).Unix()
	for i := 0; i < len(meters); {
		start, end := helsinkiDayBounds(time.Unix(meters[i].Start, 0))
		next := start
		var dayKWh, dayCost, daySum float64
		var curve []float64
		complete := true
		for i < len(meters) && meters[i].Start < end {
			r := meters[i]
			i++
			if r.Start != next {
				complete = false
			}
			next = r.End
			for _, q := range meterQuarters(r, prices, cfg) {
				if !q.priced {
					complete = false
					continue
				}
				dayKWh += q.kwh
				dayCost += q.kwh * q.allC
				daySum += q.allC
				curve = append(curve, q.allC)
				if q.start >= recent {
					recentCost += q.kwh * q.allC
					recentKWh += q.kwh
					recentQuarters++
				}
			}
		}
		if !complete || next != end || dayKWh <= 0 {
			continue
		}
		energy += dayKWh
		totalCost += dayCost
		flatCost += dayKWh * daySum / float64(len(curve))
		tips.Days++
		tips.SaunaEuro += 3 * max(0, dayCost/dayKWh-cheapestAverage(curve, 4)) / 100
		tips.PreheatEuro += 15 * max(0, dayCost/dayKWh-cheapestAverage(curve, 12)) / 100
	}
	switch {
	case tips.Days < minTipDays:
		tips = energyTips{}
	case energy > 0:
		// What the hours chosen within each day cost against spreading the same
		// daily use evenly, scaled to a year.
		tips.TimingEuro = (totalCost - flatCost) / 100 * 365 / float64(tips.Days)
		tips.SaunaEuro /= float64(tips.Days)
		tips.PreheatEuro /= float64(tips.Days)
		// Only a nearly full year weights winter and summer as a year does.
		if tips.Days >= minYearDays {
			tips.YearPrice = floatPtr(totalCost / energy)
		}
	}
	if recentQuarters >= minRecentQuarters && recentKWh > 0 {
		return tips, floatPtr(recentCost / recentKWh)
	}
	return tips, nil
}

func (a *app) energyHistory(ctx context.Context, cfg db.EnergyConfig, m thermalModel, prices []db.SpotPrice, today time.Time, outdoor, indoor []string, station map[int64]*float64) (energyTips, *float64, error) {
	from := today.AddDate(-1, 0, 0).Unix()
	to := today.Unix()
	meters, err := a.MeterReadingsRange(ctx, db.MeterReadingsRangeParams{Gateway: cfg.Gateway, Start: from, Start_2: to})
	if err != nil {
		return energyTips{}, nil, err
	}
	tips, recent := timingHistory(cfg, meters, prices, today)
	if m.Kind != "fit" {
		return tips, recent, nil
	}
	out, err := a.roleTempBuckets(ctx, outdoor, from, to, 3600)
	if err != nil {
		return tips, nil, err
	}
	in, err := a.roleTempBuckets(ctx, indoor, from, to, 3600)
	if err != nil {
		return tips, nil, err
	}
	var home, away, lag float64
	var n, known int
	for h := from; h < to; h += 3600 {
		v, ok := out[h]
		if !ok {
			if station[h] == nil {
				continue
			}
			v = *station[h]
		}
		if n == 0 {
			lag = v
		} else {
			lag = ewmaStep(lag, v, 1, m.LagHours)
		}
		n++
		tin, covered := in[h]
		if !covered {
			continue
		}
		known++
		target, saving := cfg.UnoccupiedTempC, &away
		if occupancyFromIndoor(tin, v, cfg.UnoccupiedTempC, cfg.OccupiedTempC) > 0 {
			target, saving = cfg.OccupiedTempC, &home
		}
		input := powerInput{Timestamp: h, Tin: target, ToutLag: lag, Latitude: nullFloatPtr(cfg.Latitude), MaxHeatKW: nullFloatPtr(cfg.MaxHeatKw)}
		_, heat := m.predictPower(input)
		input.Tin--
		_, lower := m.predictPower(input)
		*saving += heat - lower
	}
	// Hours without an indoor reading have no evidence of occupancy, so they are
	// left out and the year is scaled up from those that have one.
	if n >= 330*24 && known*10 >= n*9 {
		scale := float64(to-from) / 3600 / float64(known)
		tips.HomeKWh = floatPtr(home * scale)
		tips.AwayKWh = floatPtr(away * scale)
	}
	return tips, recent, nil
}

func expectedPrice(cfg db.EnergyConfig, burn *burnRate, prices []db.SpotPrice, recent *float64, today time.Time) (*float64, string) {
	if cfg.FixedPriceC.Valid {
		return floatPtr(cfg.FixedPriceC.Float64), "fixed price"
	}
	if recent != nil {
		return recent, "30-day meter average"
	}

	var sum float64
	var n int
	start := today.AddDate(0, 0, -30).Unix()
	for _, p := range prices {
		if p.Start >= start && p.Start < today.Unix() {
			for q := p.Start; q < p.End; q += 900 {
				sum += computePriceBreakdown(q, p.EurMwh, cfg).AllInC
				n++
			}
		}
	}
	if n >= minRecentQuarters {
		return floatPtr(sum / float64(n)), "recent price average"
	}
	return burn.PriceNowC, "current price"
}

// 80% error of a daily mean outdoor forecast in °C, between FMI's published
// next-day accuracy and raw-model errors (see AGENTS.md).
func weatherErrorC(lead int) float64 {
	return 2.5 + 0.7*float64(lead-1)
}

// A colder or milder winter than the few seen so far is the dominant
// long-range uncertainty. A fifth either way is a humble 80% guess.
const winterSpread = 0.2

// scaledRange keeps the bounds ordered when the cost is negative.
func scaledRange(cost, low, high float64) (*float64, *float64) {
	a, b := cost*low, cost*high
	return floatPtr(min(a, b)), floatPtr(max(a, b))
}

func spread(central, model, weather float64) float64 {
	return math.Hypot(central*model/100, weather)
}

// buildOutlook needs fitted error bands: without them a range would show only the
// weather spread and look more certain than the model is.
func buildOutlook(cfg db.EnergyConfig, m thermalModel, burn *burnRate, prices []db.SpotPrice, fc []db.WeatherForecast, today time.Time, lag, owed float64, expected *float64, basis string, station map[int64]*float64) *energyOutlook {
	if m.DailyBandPct == nil || m.WeeklyBandPct == nil {
		return nil
	}
	dailyPct, weeklyPct := *m.DailyBandPct, *m.WeeklyBandPct
	o := &energyOutlook{ExpectedC: expected, PriceBasis: basis}
	stays := staysFromConfig(cfg)
	var week, euro, colder, warmer, metered, meteredEuro float64
	complete, priced := true, true
	lags := [3]float64{lag, lag, lag}
	shortfall := [3]float64{owed, owed, owed}
	lagKnown := true
	for i := range 7 {
		date := today.AddDate(0, 0, i)
		day := energyDay{Start: date.Unix()}
		var kwh [3]float64
		var cost float64
		known, valid := true, true
		if i == 0 {
			if burn.TodayKWh == nil {
				known = false
			} else {
				kwh = [3]float64{*burn.TodayKWh, *burn.TodayKWh, *burn.TodayKWh}
				if burn.TodayEur != nil {
					cost = *burn.TodayEur
				} else {
					valid = false
				}
				day.Measured = burn.Measured
				day.Estimated = burn.PricedQuarters < burn.TotalQuarters
			}
		} else {
			target, occ := targetForDate(cfg, stays, date)
			shift := [3]float64{0, -weatherErrorC(i), weatherErrorC(i)}
			// The lag runs through every quarter so a gap restarts it from the
			// next forecast value instead of carrying a stale state across.
			for q := date.Unix(); q < date.AddDate(0, 0, 1).Unix(); q += 900 {
				out, ok := interpolateForecast(fc, q)
				if !ok {
					known, lagKnown = false, false
					continue
				}
				for k := range lags {
					if lagKnown {
						lags[k] = ewmaStep(lags[k], out+shift[k], 0.25, m.LagHours)
					} else {
						// Nothing is known about the heat owed across a gap either.
						lags[k], shortfall[k] = out+shift[k], 0
					}
				}
				lagKnown = true
				for k := range kwh {
					kw, _ := m.predictCapped(powerInput{Timestamp: q, Tin: target, Occupied: occ, ToutLag: lags[k], Latitude: nullFloatPtr(cfg.Latitude), MaxHeatKW: nullFloatPtr(cfg.MaxHeatKw)}, &shortfall[k], 0.25)
					kwh[k] += kw / 4
					if k > 0 || !known {
						continue
					}
					if bd, _, ok := priceAt(cfg, prices, q); ok {
						cost += kw * bd.AllInC / 400
					} else if expected != nil {
						day.Estimated = true
						cost += kw * (*expected) / 400
					} else {
						valid = false
					}
				}
			}
		}
		if !known {
			// Today waits on live sensors; the total then covers the six forecast days.
			complete = complete && i == 0
			o.Days = append(o.Days, day)
			continue
		}
		o.WeekDays++
		c := kwh[0]
		day.KWh = floatPtr(c)
		if !day.Measured {
			up, down := spread(c, dailyPct, kwh[1]-c), spread(c, dailyPct, c-kwh[2])
			day.Low, day.High = floatPtr(max(0, c-down)), floatPtr(c+up)
		}
		if valid {
			day.Euro = floatPtr(cost)
			if day.Low != nil && c > 0 {
				day.EuroLow, day.EuroHigh = scaledRange(cost, *day.Low/c, *day.High/c)
			}
		} else {
			priced = false
		}
		week += c
		euro += cost
		if day.Measured {
			metered += c
			meteredEuro += cost
		}
		// Forecast errors are correlated across days, so weather spreads add up.
		colder += kwh[1] - c
		warmer += c - kwh[2]
		o.Days = append(o.Days, day)
	}
	if !complete || week <= 0 {
		o.WeekDays = 0
	} else {
		// A metered day is known, so only the modelled days carry the error band.
		modelled := week - metered
		low := max(0, modelled-spread(modelled, weeklyPct, warmer))
		high := modelled + spread(modelled, weeklyPct, colder)
		o.WeekKWh = floatPtr(week)
		o.WeekLow, o.WeekHigh = floatPtr(metered+low), floatPtr(metered+high)
		if priced {
			o.WeekEuro = floatPtr(euro)
			o.WeekEuroLow, o.WeekEuroHigh = floatPtr(euro), floatPtr(euro)
			if modelled > 0 {
				lo, hi := scaledRange(euro-meteredEuro, low/modelled, high/modelled)
				o.WeekEuroLow, o.WeekEuroHigh = floatPtr(meteredEuro+*lo), floatPtr(meteredEuro+*hi)
			}
		}
	}
	if len(station) > 0 {
		normals := stationNormals(station)
		start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, helsinkiLoc)
		o.Month = normalProjection(cfg, m, weeklyPct, normals, start, start.AddDate(0, 1, 0))
		end := time.Date(today.Year(), time.June, 1, 0, 0, 0, 0, helsinkiLoc)
		if today.Month() >= time.September {
			end = end.AddDate(1, 0, 0)
		}
		if today.Before(end) {
			o.Season = normalProjection(cfg, m, weeklyPct, normals, today, end)
		}
	}
	return o
}

type normalDay struct {
	temp  float64
	years int
}

func dayKey(d time.Time) int { return int(d.Month())*100 + d.Day() }

// minNormalHours keeps a calendar date in a year's record only when the station
// reported most of that day.
const minNormalHours = 20

// stationNormals averages, for each calendar date, the daily means of the years in
// which the station covered that date.
func stationNormals(station map[int64]*float64) map[int]normalDay {
	type acc struct {
		sum   float64
		count int
	}
	byDay := map[time.Time]*acc{}
	for ts, v := range station {
		t := time.Unix(ts, 0).In(helsinkiLoc)
		date := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, helsinkiLoc)
		if byDay[date] == nil {
			byDay[date] = &acc{}
		}
		byDay[date].sum += *v
		byDay[date].count++
	}
	normals := map[int]normalDay{}
	for date, a := range byDay {
		if a.count < minNormalHours {
			continue
		}
		key := dayKey(date)
		n := normals[key]
		n.temp = (n.temp*float64(n.years) + a.sum/float64(a.count)) / float64(n.years+1)
		n.years++
		normals[key] = n
	}
	return normals
}

func normalProjection(cfg db.EnergyConfig, m thermalModel, weeklyPct float64, normals map[int]normalDay, start, end time.Time) *projection {
	stays := staysFromConfig(cfg)
	p := &projection{End: end.Unix()}
	var days int
	var lag, shortfall float64
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		normal, ok := normals[dayKey(d)]
		if !ok && dayKey(d) == 229 {
			normal, ok = normals[228]
		}
		if !ok {
			return nil
		}
		if p.Years == 0 || normal.years < p.Years {
			p.Years = normal.years
		}
		if days == 0 {
			lag = normal.temp
		}
		days++
		target, occ := targetForDate(cfg, stays, d)
		for h := d.Unix(); h < d.AddDate(0, 0, 1).Unix(); h += 3600 {
			lag = ewmaStep(lag, normal.temp, 1, m.LagHours)
			kw, _ := m.predictCapped(powerInput{Timestamp: h, Tin: target, Occupied: occ, ToutLag: lag, Latitude: nullFloatPtr(cfg.Latitude), MaxHeatKW: nullFloatPtr(cfg.MaxHeatKw)}, &shortfall, 1)
			p.KWh += kw
		}
	}
	// Model bias persists across weeks, so the weekly share does not shrink.
	band := spread(p.KWh, weeklyPct, p.KWh*winterSpread)
	p.Low, p.High = max(0, p.KWh-band), p.KWh+band
	return p
}
