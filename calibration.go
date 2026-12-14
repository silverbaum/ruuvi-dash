// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

// Split cold-day means into two robust clusters. Require repeated evidence for
// both modes, so a single unusual stay or one thermostat doesn't set defaults.
func learnTargets(days []dailySample) (*float64, *float64) {
	var x []float64
	for _, d := range days {
		if d.HasIndoor && d.MeanTout < 5 && d.MeanTin >= -10 && d.MeanTin <= 40 {
			x = append(x, d.MeanTin)
		}
	}
	if len(x) < 20 {
		return nil, nil
	}
	lo, hi := percentile(x, 10), percentile(x, 90)
	for range 20 {
		var a, b []float64
		for _, v := range x {
			if v < (lo+hi)/2 {
				a = append(a, v)
			} else {
				b = append(b, v)
			}
		}
		if min(len(a), len(b)) < 5 {
			return nil, nil
		}
		l, h := medianFloat(a), medianFloat(b)
		if l == lo && h == hi {
			break
		}
		lo, hi = l, h
	}
	if hi-lo < 2 {
		return nil, nil
	}
	return floatPtr(math.Round(lo*10) / 10), floatPtr(math.Round(hi*10) / 10)
}

type stationOffsets [24]float64

type stationCalibration struct {
	Station int64
	Offsets stationOffsets
}

func modelOffsets(m db.EnergyModel, cfg db.EnergyConfig) stationOffsets {
	var cal stationCalibration
	if !cfg.ResolvedStation.Valid || json.Unmarshal([]byte(m.StationOffsets), &cal) != nil || cal.Station != cfg.ResolvedStation.Int64 {
		return stationOffsets{}
	}
	return cal.Offsets
}

func localHour(ts int64) int { return time.Unix(ts, 0).In(helsinkiLoc).Hour() }

func calibrateStation(days []dailySample) stationOffsets {
	var sums stationOffsets
	var counts [24]int
	for _, d := range days {
		for _, h := range d.Hours {
			if h.Station == nil || h.NoSensor {
				continue
			}
			k := localHour(h.HourStart)
			sums[k] += h.Tout - *h.Station
			counts[k]++
		}
	}
	for k, n := range counts {
		if n < 7 {
			sums[k] = 0
		} else {
			sums[k] /= float64(n)
		}
	}
	return sums
}

func (o stationOffsets) apply(hours []hourlyJoin, stationOnly bool) []hourlyJoin {
	out := append([]hourlyJoin(nil), hours...)
	for i, h := range out {
		if h.Station != nil && (h.NoSensor || stationOnly) {
			out[i].Tout = *h.Station + o[localHour(h.HourStart)]
		}
	}
	return out
}

func forecastDays(m thermalModel, lag map[int64]float64, days []dailySample, opts fitOptions) []float64 {
	low, high := normalizeSetpoints(opts.UnoccupiedTempC, opts.OccupiedTempC)
	preds := make([]float64, len(days))
	var shortfall float64
	next := int64(-1)
	for i, d := range days {
		// A binary stay is the only indoor information available to the forecast.
		tin, occ := low, 0.0
		if !opts.NoStays && d.HasIndoor && occupancyFromIndoor(d.MeanTin, d.MeanTout, low, high) > 0 {
			tin, occ = high, 1
		}
		// Heat owed under the cap carries over only from the hour just before.
		if len(d.Hours) == 0 || d.Hours[0].HourStart != next {
			shortfall = 0
		}
		if len(d.Hours) > 0 {
			next = d.Hours[len(d.Hours)-1].HourStart + 3600
		}
		for _, h := range d.Hours {
			kw, _ := m.predictCapped(powerInput{Timestamp: h.HourStart, Tin: tin, ToutLag: lag[h.HourStart], Latitude: opts.Latitude, Occupied: occ, MaxHeatKW: opts.MaxHeatKW}, &shortfall, 1)
			preds[i] += kw
		}
		preds[i] *= 24 / float64(len(d.Hours))
	}
	return preds
}

// Bands are relative to the prediction: absolute errors from a mostly summer
// test block would understate winter days several times over.
func forecastBands(days []dailySample, actual, pred []float64) (*float64, *float64) {
	var daily, weekly []float64
	var errSum, predSum float64
	for i, d := range days {
		if pred[i] >= 1 {
			daily = append(daily, 100*math.Abs(actual[i]-pred[i])/pred[i])
		}
		errSum += actual[i] - pred[i]
		predSum += pred[i]
		if i >= 7 {
			errSum -= actual[i-7] - pred[i-7]
			predSum -= pred[i-7]
		}
		if i >= 6 && d.Day-days[i-6].Day == 6*86400 && predSum >= 7 {
			weekly = append(weekly, 100*math.Abs(errSum)/predSum)
		}
	}
	band := func(v []float64) *float64 {
		if len(v) < 10 {
			return nil
		}
		return floatPtr(percentile(v, 80))
	}
	return band(daily), band(weekly)
}

func effectiveTargets(cfg db.EnergyConfig, m thermalModel) db.EnergyConfig {
	if !cfg.ManualTargets && m.LearnedLow != nil && m.LearnedHigh != nil {
		cfg.UnoccupiedTempC, cfg.OccupiedTempC = *m.LearnedLow, *m.LearnedHigh
	}
	return cfg
}

// During cooling, loss minus heat supplied by the meter and sun comes
// out of storage. Estimate capacity without using the fitted capacity.
func meteredCooldown(hours []hourlyJoin, m energyModelSummary, opts fitOptions) *tauCheck {
	if m.TauHours == nil || m.UAKWPerK <= 0 {
		return nil
	}
	res := &tauCheck{ModelTauHours: m.TauHours}
	var cross, squaredDrop float64
	lag := computeLagMap(hours, m.LagHours)
	for i := 0; i < len(hours); {
		j := i
		var balance float64
		for ; j < len(hours); j++ {
			h := hours[j]
			if h.MissingIndoor || h.Tout >= 5 || h.TinLast > h.TinFirst+0.02 || h.Tin-h.Tout < 2 || (j > i && (h.HourStart != hours[j-1].HourStart+3600 || math.Abs(h.TinFirst-hours[j-1].TinLast) > 0.1)) {
				break
			}
			out := lag[h.HourStart]
			loss := m.UAKWPerK * (h.Tin - out)
			if m.KneeC != nil && m.UAColdKWPerK != nil {
				loss += (*m.UAColdKWPerK - m.UAKWPerK) * max(0, *m.KneeC-out)
			}
			occ := occupancyFromIndoor(h.Tin, h.Tout, opts.UnoccupiedTempC, opts.OccupiedTempC)
			supplied := max(0, h.KWh-m.BaseKW-occ*m.OccKW) + m.SolarGainKWPerKWM2*solarMeanIrradianceKWM2(h.HourStart, opts.Latitude)
			balance += loss - supplied
		}
		if j-i >= 3 {
			drop := hours[i].TinFirst - hours[j-1].TinLast
			if drop >= 0.5 {
				// Fit energy released against degrees lost through the origin.
				// Tiny thermostat cycles carry little information about capacity.
				cross += drop * balance
				squaredDrop += drop * drop
				res.Episodes++
			}
		}
		i = max(i+1, j)
	}
	if res.Episodes == 0 {
		res.Warning = "No metered cool-downs to check heat storage yet. Coasting advice is hidden."
		return res
	}
	emp := cross / squaredDrop / m.UAKWPerK
	pct := math.Abs(emp-*m.TauHours) / *m.TauHours * 100
	res.EmpiricalTauHours = &emp
	res.DisagreementPct = &pct
	if pct > 40 {
		res.Warning = fmt.Sprintf("Metered cool-downs suggest %.0f hours, compared with %.0f hours in the model. The %.0f%% difference exceeds 40%%, so coasting advice is hidden.", emp, *m.TauHours, pct)
	}
	return res
}
