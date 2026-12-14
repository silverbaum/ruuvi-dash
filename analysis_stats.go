// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// localDaySummary holds time-weighted daily statistics for one sensor and one local date.
type localDaySummary struct {
	Date                string   `json:"date"`
	DayStart            int64    `json:"dayStart"`
	DayEnd              int64    `json:"dayEnd"`
	TempMean            *float64 `json:"tempMean,omitempty"`
	TempMin             *float64 `json:"tempMin,omitempty"`
	TempMax             *float64 `json:"tempMax,omitempty"`
	TempMinAt           int64    `json:"tempMinAt,omitempty"`
	TempMaxAt           int64    `json:"tempMaxAt,omitempty"`
	TempRange           *float64 `json:"tempRange,omitempty"`
	DaytimeTempMean     *float64 `json:"daytimeTempMean,omitempty"`
	NighttimeTempMean   *float64 `json:"nighttimeTempMean,omitempty"`
	HumidityMean        *float64 `json:"humidityMean,omitempty"`
	HumidityMin         *float64 `json:"humidityMin,omitempty"`
	HumidityMax         *float64 `json:"humidityMax,omitempty"`
	DewPointMean        *float64 `json:"dewPointMean,omitempty"`
	PressureChange      *float64 `json:"pressureChange,omitempty"`
	CoveredSeconds      int64    `json:"coveredSeconds"`
	MissingSeconds      int64    `json:"missingSeconds"`
	CoveragePct         float64  `json:"coveragePct"`
	TempOutsideMins     float64  `json:"tempOutsideMinutes,omitempty"`
	HumidityOutsideMins float64  `json:"humidityOutsideMinutes,omitempty"`
}

// overnightSummary holds overnight (22:00-06:00 local time, labeled by start date) behavior.
type overnightSummary struct {
	Date             string   `json:"date"`
	NightStart       int64    `json:"nightStart"`
	NightEnd         int64    `json:"nightEnd"`
	EveningTemp      *float64 `json:"eveningTemp,omitempty"`
	MorningTemp      *float64 `json:"morningTemp,omitempty"`
	TempChange       *float64 `json:"tempChange,omitempty"`
	RatePerHour      *float64 `json:"ratePerHour,omitempty"`
	HumidityChange   *float64 `json:"humidityChange,omitempty"`
	DewPointChange   *float64 `json:"dewPointChange,omitempty"`
	LowestTemp       *float64 `json:"lowestTemp,omitempty"`
	LowestTempAt     int64    `json:"lowestTempAt,omitempty"`
	CoveredSeconds   int64    `json:"coveredSeconds"`
	TotalSeconds     int64    `json:"totalSeconds"`
	CoveragePct      float64  `json:"coveragePct"`
	Qualifying       bool     `json:"qualifying"`
	IncompleteReason string   `json:"incompleteReason,omitempty"`
}

type overnightAggregate struct {
	TotalEvaluated int                `json:"totalEvaluated"`
	Qualifying     int                `json:"qualifying"`
	MeanChange     *float64           `json:"meanChange,omitempty"`
	MedianChange   *float64           `json:"medianChange,omitempty"`
	MeanRatePerHr  *float64           `json:"meanRatePerHour,omitempty"`
	Nights         []overnightSummary `json:"nights"`
}

// rangeEvaluation summarizes time spent within/outside owner-configured bounds for one metric.
type rangeEvaluation struct {
	Metric                  string   `json:"metric"` // "temperature" or "humidity"
	Min                     *float64 `json:"min,omitempty"`
	Max                     *float64 `json:"max,omitempty"`
	BelowSeconds            int64    `json:"belowSeconds"`
	WithinSeconds           int64    `json:"withinSeconds"`
	AboveSeconds            int64    `json:"aboveSeconds"`
	UncoveredSeconds        int64    `json:"uncoveredSeconds"`
	TotalSeconds            int64    `json:"totalSeconds"`
	PctOutsideCovered       float64  `json:"pctOutsideCovered"`
	ExcursionCount          int      `json:"excursionCount"`
	LongestExcursionSeconds int64    `json:"longestExcursionSeconds"`
	LargestExcursionAmount  float64  `json:"largestExcursionAmount"`
	LargestExcursionAt      int64    `json:"largestExcursionAt,omitempty"`
	TypicalHour             *int     `json:"typicalHour,omitempty"`
	AvgRecoveryMinutes      *float64 `json:"avgRecoveryMinutes,omitempty"`
}

func (ev rangeEvaluation) coveredSeconds() int64 {
	return ev.BelowSeconds + ev.WithinSeconds + ev.AboveSeconds
}

func (ev rangeEvaluation) pctOfCovered(seconds int64) float64 {
	if ev.coveredSeconds() == 0 {
		return 0
	}
	return round1(100 * float64(seconds) / float64(ev.coveredSeconds()))
}

func (ev rangeEvaluation) belowPct() float64 { return ev.pctOfCovered(ev.BelowSeconds) }
func (ev rangeEvaluation) abovePct() float64 { return ev.pctOfCovered(ev.AboveSeconds) }

// crossSensorPair summarizes overlapping statistical relationships between two sensors.
type crossSensorPair struct {
	SensorA               string   `json:"sensorA"` // report-local ID
	SensorB               string   `json:"sensorB"` // report-local ID
	MacA                  string   `json:"macA"`
	MacB                  string   `json:"macB"`
	Metric                string   `json:"metric"`
	MeanDiff              float64  `json:"meanDiff"` // A - B
	DiffSD                float64  `json:"diffSd"`
	BaselineMeanDiff      *float64 `json:"baselineMeanDiff,omitempty"`
	OvernightDiffChange   *float64 `json:"overnightDiffChange,omitempty"`
	OvernightSharedNights int      `json:"overnightSharedNights,omitempty"`
	Correlation           *float64 `json:"correlation,omitempty"`
	ChangeCorrelation     *float64 `json:"changeCorrelation,omitempty"`
	BestLagMinutes        *int     `json:"bestLagMinutes,omitempty"`
	BestLagCorrelation    *float64 `json:"bestLagCorrelation,omitempty"`
	SharedSeconds         int64    `json:"sharedSeconds"`
	OverlapPct            float64  `json:"overlapPct"`
	QualifyingSlots       int      `json:"qualifyingSlots"`
	IndoorOutdoor         bool     `json:"indoorOutdoor,omitempty"`
}

// supportedSegment represents one reading held across [Start, End) within a period.
type supportedSegment struct {
	obs      observation
	start    int64
	end      int64
	observed bool
}

// buildSegments constructs supported intervals clipped to [spanStart, spanEnd],
// capping each reading's hold duration at limit seconds.
func buildSegments(readings []observation, spanStart, spanEnd, now, limit int64) []supportedSegment {
	if len(readings) == 0 || spanEnd <= spanStart {
		return nil
	}
	var segs []supportedSegment
	for i := range readings {
		cur := readings[i]
		if cur.Time > spanEnd {
			break
		}
		holdUntil := min(now, cur.Time+limit)
		if i+1 < len(readings) && readings[i+1].Time < holdUntil {
			holdUntil = readings[i+1].Time
		}
		segStart := max(cur.Time, spanStart)
		segEnd := min(holdUntil, spanEnd)
		observed := cur.Time > spanStart && cur.Time <= spanEnd
		if segEnd <= segStart && !observed {
			continue
		}
		if segEnd < segStart {
			segEnd = segStart
		}
		segs = append(segs, supportedSegment{obs: cur, start: segStart, end: segEnd, observed: observed})
	}
	return segs
}

type dayAccum struct {
	date             string
	dayStart, dayEnd int64
	temp, hum, dew   weighted
	dayTemp          weighted
	nightTemp        weighted
	tempMinAt        int64
	tempMaxAt        int64
	firstPres        *float64
	lastPres         *float64
	tempOutsideSecs  int64
	humOutsideSecs   int64
}

type nightAccum struct {
	date         string
	start, end   int64
	eveningEnd   int64
	morningStart int64
	temp         weighted
	eveningTemp  weighted
	morningTemp  weighted
	eveningHum   weighted
	morningHum   weighted
	eveningDew   weighted
	morningDew   weighted
	lowestTempAt int64
}

// computeDailyAndOvernight splits supported segments at local midnight, 06:00 and 22:00
// boundaries (handling 23h and 25h DST days accurately via actual elapsed Unix seconds).
func computeDailyAndOvernight(segs []supportedSegment, spanStart, spanEnd int64, ref sensorRef, zone *time.Location) ([]localDaySummary, overnightAggregate) {
	if len(segs) == 0 || spanEnd <= spanStart {
		return nil, overnightAggregate{}
	}
	days := map[string]*dayAccum{}
	nights := map[string]*nightAccum{}

	getDay := func(t time.Time) *dayAccum {
		y, m, d := t.Date()
		key := t.Format("2006-01-02")
		acc, ok := days[key]
		if !ok {
			ds := time.Date(y, m, d, 0, 0, 0, 0, zone).Unix()
			de := time.Date(y, m, d+1, 0, 0, 0, 0, zone).Unix()
			acc = &dayAccum{date: key, dayStart: max(ds, spanStart), dayEnd: min(de, spanEnd)}
			days[key] = acc
		}
		return acc
	}

	getNight := func(nightDate time.Time) *nightAccum {
		y, m, d := nightDate.Date()
		key := nightDate.Format("2006-01-02")
		acc, ok := nights[key]
		if !ok {
			ns := time.Date(y, m, d, 22, 0, 0, 0, zone).Unix()
			ne := time.Date(y, m, d+1, 6, 0, 0, 0, zone).Unix()
			acc = &nightAccum{
				date:         key,
				start:        ns,
				end:          ne,
				eveningEnd:   ns + 1800,
				morningStart: ne - 1800,
			}
			nights[key] = acc
		}
		return acc
	}

	// Pre-populate nights that overlap the span so incomplete/missing nights are also counted.
	if spanEnd-spanStart >= 8*3600 {
		startLocal := time.Unix(spanStart, 0).In(zone)
		endLocal := time.Unix(spanEnd, 0).In(zone)
		y, m, d := startLocal.Date()
		cursorDate := time.Date(y, m, d-1, 0, 0, 0, 0, zone)
		for cursorDate.Unix() <= endLocal.Unix() {
			ny, nm, nd := cursorDate.Date()
			ns := time.Date(ny, nm, nd, 22, 0, 0, 0, zone).Unix()
			ne := time.Date(ny, nm, nd+1, 6, 0, 0, 0, zone).Unix()
			// Only evaluate nights whose full 22:00-06:00 window falls inside [spanStart, spanEnd].
			if ns >= spanStart && ne <= spanEnd {
				_ = getNight(cursorDate)
			}
			cursorDate = time.Date(ny, nm, nd+1, 0, 0, 0, 0, zone)
		}
	}

	nextBoundary := func(ts int64) int64 {
		lt := time.Unix(ts, 0).In(zone)
		y, m, d := lt.Date()
		candidates := []int64{
			time.Date(y, m, d, 6, 0, 0, 0, zone).Unix(),
			time.Date(y, m, d, 22, 0, 0, 0, zone).Unix(),
			time.Date(y, m, d+1, 0, 0, 0, 0, zone).Unix(),
		}
		// Also include evening/morning 30m night boundaries (22:30, 05:30).
		candidates = append(candidates,
			time.Date(y, m, d, 5, 30, 0, 0, zone).Unix(),
			time.Date(y, m, d, 22, 30, 0, 0, zone).Unix(),
		)
		best := int64(math.MaxInt64)
		for _, c := range candidates {
			if c > ts && c < best {
				best = c
			}
		}
		if best == math.MaxInt64 {
			return ts + 3600
		}
		return best
	}

	for _, seg := range segs {
		vals := seg.obs.values()
		temp, hum, pres, dew := vals[0], vals[1], vals[2], vals[3]
		cur := seg.start
		// Handle zero-duration point observation at boundary.
		if seg.end == seg.start {
			lt := time.Unix(cur, 0).In(zone)
			acc := getDay(lt)
			if !acc.temp.seen || temp < acc.temp.lo {
				acc.tempMinAt = seg.obs.Time
			}
			if !acc.temp.seen || temp > acc.temp.hi {
				acc.tempMaxAt = seg.obs.Time
			}
			acc.temp.add(temp, 0)
			acc.hum.add(hum, 0)
			if !math.IsNaN(dew) {
				acc.dew.add(dew, 0)
			}
			continue
		}
		for cur < seg.end {
			nb := nextBoundary(cur)
			until := min(seg.end, nb)
			dt := until - cur
			lt := time.Unix(cur, 0).In(zone)
			acc := getDay(lt)
			if !acc.temp.seen || temp < acc.temp.lo {
				acc.tempMinAt = seg.obs.Time
			}
			if !acc.temp.seen || temp > acc.temp.hi {
				acc.tempMaxAt = seg.obs.Time
			}
			acc.temp.add(temp, dt)
			acc.hum.add(hum, dt)
			if !math.IsNaN(dew) {
				acc.dew.add(dew, dt)
			}
			if acc.firstPres == nil {
				v := pres
				acc.firstPres = &v
			}
			v := pres
			acc.lastPres = &v

			if (ref.TempMin != nil && temp < *ref.TempMin) || (ref.TempMax != nil && temp > *ref.TempMax) {
				acc.tempOutsideSecs += dt
			}
			if (ref.HumidityMin != nil && hum < *ref.HumidityMin) || (ref.HumidityMax != nil && hum > *ref.HumidityMax) {
				acc.humOutsideSecs += dt
			}

			hour := lt.Hour()
			if hour >= 6 && hour < 22 {
				acc.dayTemp.add(temp, dt)
			} else {
				acc.nightTemp.add(temp, dt)
				// Attribute to the night labeled by its starting date.
				y, m, d := lt.Date()
				var nightDate time.Time
				if hour >= 22 {
					nightDate = time.Date(y, m, d, 0, 0, 0, 0, zone)
				} else {
					nightDate = time.Date(y, m, d-1, 0, 0, 0, 0, zone)
				}
				nKey := nightDate.Format("2006-01-02")
				if na, ok := nights[nKey]; ok {
					if !na.temp.seen || temp < na.temp.lo {
						na.lowestTempAt = seg.obs.Time
					}
					na.temp.add(temp, dt)
					if cur < na.eveningEnd {
						evDt := min(until, na.eveningEnd) - cur
						if evDt > 0 {
							na.eveningTemp.add(temp, evDt)
							na.eveningHum.add(hum, evDt)
							if !math.IsNaN(dew) {
								na.eveningDew.add(dew, evDt)
							}
						}
					}
					if until > na.morningStart {
						mStart := max(cur, na.morningStart)
						mDt := until - mStart
						if mDt > 0 {
							na.morningTemp.add(temp, mDt)
							na.morningHum.add(hum, mDt)
							if !math.IsNaN(dew) {
								na.morningDew.add(dew, mDt)
							}
						}
					}
				}
			}
			cur = until
		}
	}

	dayList := make([]localDaySummary, 0, len(days))
	for _, acc := range days {
		total := max(int64(1), acc.dayEnd-acc.dayStart)
		cov := min(acc.temp.seconds, total)
		miss := max(int64(0), total-cov)
		ds := localDaySummary{
			Date:                acc.date,
			DayStart:            acc.dayStart,
			DayEnd:              acc.dayEnd,
			CoveredSeconds:      cov,
			MissingSeconds:      miss,
			CoveragePct:         round1(100 * float64(cov) / float64(total)),
			TempOutsideMins:     round1(float64(acc.tempOutsideSecs) / 60),
			HumidityOutsideMins: round1(float64(acc.humOutsideSecs) / 60),
		}
		if acc.temp.seconds > 0 {
			m := round2(acc.temp.mean)
			ds.TempMean = &m
		}
		if acc.temp.seen {
			lo, hi := round2(acc.temp.lo), round2(acc.temp.hi)
			rng := round2(acc.temp.hi - acc.temp.lo)
			ds.TempMin, ds.TempMax, ds.TempRange = &lo, &hi, &rng
			ds.TempMinAt, ds.TempMaxAt = acc.tempMinAt, acc.tempMaxAt
		}
		if acc.dayTemp.seconds > 0 {
			m := round2(acc.dayTemp.mean)
			ds.DaytimeTempMean = &m
		}
		if acc.nightTemp.seconds > 0 {
			m := round2(acc.nightTemp.mean)
			ds.NighttimeTempMean = &m
		}
		if acc.hum.seconds > 0 {
			m := round1(acc.hum.mean)
			ds.HumidityMean = &m
		}
		if acc.hum.seen {
			lo, hi := round1(acc.hum.lo), round1(acc.hum.hi)
			ds.HumidityMin, ds.HumidityMax = &lo, &hi
		}
		if acc.dew.seconds > 0 {
			m := round2(acc.dew.mean)
			ds.DewPointMean = &m
		}
		if acc.firstPres != nil && acc.lastPres != nil {
			diff := round2(*acc.lastPres - *acc.firstPres)
			ds.PressureChange = &diff
		}
		dayList = append(dayList, ds)
	}
	slices.SortFunc(dayList, func(a, b localDaySummary) int { return cmp.Compare(a.Date, b.Date) })

	nightList := make([]overnightSummary, 0, len(nights))
	var qualChanges, qualRates []float64
	for _, na := range nights {
		total := max(int64(1), na.end-na.start)
		cov := min(na.temp.seconds, total)
		covPct := round1(100 * float64(cov) / float64(total))
		ns := overnightSummary{
			Date:           na.date,
			NightStart:     na.start,
			NightEnd:       na.end,
			CoveredSeconds: cov,
			TotalSeconds:   total,
			CoveragePct:    covPct,
		}
		if na.temp.seen {
			lo := round2(na.temp.lo)
			ns.LowestTemp = &lo
			ns.LowestTempAt = na.lowestTempAt
		}
		if na.eveningTemp.seconds > 0 {
			ev := round2(na.eveningTemp.mean)
			ns.EveningTemp = &ev
		}
		if na.morningTemp.seconds > 0 {
			mo := round2(na.morningTemp.mean)
			ns.MorningTemp = &mo
		}
		if na.eveningTemp.seconds > 0 && na.morningTemp.seconds > 0 {
			diff := round2(na.morningTemp.mean - na.eveningTemp.mean)
			hours := float64(na.end-na.start) / 3600.0
			rate := round2(diff / max(hours, 1.0))
			ns.TempChange = &diff
			ns.RatePerHour = &rate
			if na.eveningHum.seconds > 0 && na.morningHum.seconds > 0 {
				hd := round1(na.morningHum.mean - na.eveningHum.mean)
				ns.HumidityChange = &hd
			}
			if na.eveningDew.seconds > 0 && na.morningDew.seconds > 0 {
				dd := round2(na.morningDew.mean - na.eveningDew.mean)
				ns.DewPointChange = &dd
			}
		}
		switch {
		case covPct < 75.0:
			ns.IncompleteReason = "coverage below 75%"
		case na.eveningTemp.seconds == 0:
			ns.IncompleteReason = "missing evening boundary (22:00-22:30)"
		case na.morningTemp.seconds == 0:
			ns.IncompleteReason = "missing morning boundary (05:30-06:00)"
		default:
			ns.Qualifying = true
			if ns.TempChange != nil {
				qualChanges = append(qualChanges, *ns.TempChange)
			}
			if ns.RatePerHour != nil {
				qualRates = append(qualRates, *ns.RatePerHour)
			}
		}
		nightList = append(nightList, ns)
	}
	slices.SortFunc(nightList, func(a, b overnightSummary) int { return cmp.Compare(a.Date, b.Date) })

	agg := overnightAggregate{
		TotalEvaluated: len(nightList),
		Qualifying:     len(qualChanges),
		Nights:         nightList,
	}
	if len(qualChanges) > 0 {
		var sumC, sumR float64
		for i := range qualChanges {
			sumC += qualChanges[i]
			sumR += qualRates[i]
		}
		mc := round2(sumC / float64(len(qualChanges)))
		mr := round2(sumR / float64(len(qualRates)))
		sortedC := slices.Clone(qualChanges)
		slices.Sort(sortedC)
		med := round2(medianSorted(sortedC))
		agg.MeanChange = &mc
		agg.MedianChange = &med
		agg.MeanRatePerHr = &mr
	}
	return dayList, agg
}

// evaluateExpectedRange calculates time-weighted excursions against configured bounds.
// Missing readings never count as excursions, and excursions crossing a reporting gap
// are closed conservatively at the gap.
func evaluateExpectedRange(segs []supportedSegment, totalSpanSeconds int64, metric string, lo, hi *float64, zone *time.Location) *rangeEvaluation {
	if lo == nil && hi == nil {
		return nil
	}
	ev := &rangeEvaluation{
		Metric:       metric,
		Min:          lo,
		Max:          hi,
		TotalSeconds: max(int64(1), totalSpanSeconds),
	}
	hours := [24]int64{}
	var inExcursion bool
	var curStart, curEnd, curLastSegEnd int64
	var curPeak float64
	var curPeakAt int64
	var curDir int // -1 below, +1 above
	var recoveries []float64
	var pendingRecStart int64
	var pendingRecInRangeSecs int64
	var pendingRec bool

	closeExcursion := func(recovered bool) {
		if !inExcursion {
			return
		}
		dur := curEnd - curStart
		if dur > 0 {
			ev.ExcursionCount++
			if dur > ev.LongestExcursionSeconds {
				ev.LongestExcursionSeconds = dur
			}
			if curPeak > ev.LargestExcursionAmount {
				ev.LargestExcursionAmount = round2(curPeak)
				ev.LargestExcursionAt = curPeakAt
			}
		}
		inExcursion = false
		if recovered {
			pendingRec = true
			pendingRecStart = curEnd
			pendingRecInRangeSecs = 0
		} else {
			pendingRec = false
		}
	}

	for _, seg := range segs {
		dt := seg.end - seg.start
		if dt <= 0 {
			continue
		}
		// Conservative gap handling: if there's an uncovered gap between segments, close open excursion & cancel recovery.
		if curLastSegEnd > 0 && seg.start > curLastSegEnd {
			closeExcursion(false)
			pendingRec = false
		}
		var v float64
		if metric == "temperature" {
			v = seg.obs.Temperature
		} else {
			v = seg.obs.Humidity
		}
		state := 0
		var amount float64
		if lo != nil && v < *lo {
			state = -1
			amount = *lo - v
			ev.BelowSeconds += dt
		} else if hi != nil && v > *hi {
			state = 1
			amount = v - *hi
			ev.AboveSeconds += dt
		} else {
			ev.WithinSeconds += dt
		}
		if state != 0 {
			pendingRec = false
			lt := time.Unix(seg.start, 0).In(zone)
			hours[lt.Hour()] += dt
			if !inExcursion || curDir != state {
				closeExcursion(false)
				inExcursion = true
				curDir = state
				curStart = seg.start
				curEnd = seg.end
				curPeak = amount
				curPeakAt = seg.obs.Time
			} else {
				curEnd = seg.end
				if amount > curPeak {
					curPeak = amount
					curPeakAt = seg.obs.Time
				}
			}
		} else {
			if inExcursion {
				closeExcursion(true)
			}
			if pendingRec {
				pendingRecInRangeSecs += dt
				if pendingRecInRangeSecs >= 300 {
					recMin := round1(float64(seg.start-pendingRecStart) / 60.0)
					if recMin < 0 {
						recMin = 0
					}
					recoveries = append(recoveries, recMin)
					pendingRec = false
				}
			}
		}
		curLastSegEnd = seg.end
	}
	closeExcursion(false)

	ev.UncoveredSeconds = max(int64(0), ev.TotalSeconds-ev.coveredSeconds())
	ev.PctOutsideCovered = ev.pctOfCovered(ev.BelowSeconds + ev.AboveSeconds)
	bestH, bestSec := 0, int64(0)
	for h, sec := range hours {
		if sec > bestSec {
			bestH, bestSec = h, sec
		}
	}
	if bestSec > 0 {
		ev.TypicalHour = &bestH
	}
	if len(recoveries) > 0 {
		var sum float64
		for _, r := range recoveries {
			sum += r
		}
		avg := round1(sum / float64(len(recoveries)))
		ev.AvgRecoveryMinutes = &avg
	}
	return ev
}

// alignedGrid holds time-weighted values on a uniform grid for cross-sensor analysis.
type alignedSlot struct {
	covered int64
	vals    [4]weighted // temp, hum, pressure, dewPoint
}

type sensorGrid struct {
	start, step int64
	slots       []alignedSlot
}

func buildAlignedGrid(segs []supportedSegment, start, end, step int64) sensorGrid {
	if end <= start || step <= 0 {
		return sensorGrid{}
	}
	n := int((end - start + step - 1) / step)
	if n > 1000 {
		step = (end-start)/1000 + 1
		n = int((end - start + step - 1) / step)
	}
	g := sensorGrid{start: start, step: step, slots: make([]alignedSlot, n)}
	for _, seg := range segs {
		vals := seg.obs.values()
		cur := seg.start
		for cur < seg.end {
			idx := int((cur - start) / step)
			if idx < 0 || idx >= n {
				break
			}
			slotEnd := start + int64(idx+1)*step
			until := min(seg.end, slotEnd)
			dt := until - cur
			if dt > 0 {
				g.slots[idx].covered += dt
				for i, v := range vals {
					if !math.IsNaN(v) {
						g.slots[idx].vals[i].add(v, dt)
					}
				}
			}
			cur = until
		}
	}
	return g
}

func pearsonCorrelation(xs, ys []float64) *float64 {
	n := len(xs)
	if n < 3 || n != len(ys) {
		return nil
	}
	var sumX, sumY float64
	for i := range n {
		sumX += xs[i]
		sumY += ys[i]
	}
	mx := sumX / float64(n)
	my := sumY / float64(n)
	var sxx, syy, sxy float64
	for i := range n {
		dx := xs[i] - mx
		dy := ys[i] - my
		sxx += dx * dx
		syy += dy * dy
		sxy += dx * dy
	}
	if sxx <= 1e-12 || syy <= 1e-12 {
		return nil
	}
	r := sxy / math.Sqrt(sxx*syy)
	r = max(-1.0, min(1.0, r))
	rv := round2(r)
	return &rv
}

func crossSensorGridStep(duration int64) int64 {
	switch {
	case duration <= 2*3600:
		return 300 // 5m
	case duration <= 48*3600:
		return 900 // 15m
	case duration <= 14*86400:
		return 1800 // 30m
	case duration <= 60*86400:
		return 3600 // 1h
	default:
		return max(3600, duration/720)
	}
}

// computeCrossSensorPairs computes overlapping pairwise relationships across visible sensors.
// Deterministic ordering by sensor position; caps returned pairs to top maxPairs while returning total count.
func computeCrossSensorPairs(
	refs []sensorRef,
	focusGrids map[string]sensorGrid,
	baseGrids map[string]sensorGrid,
	overnights map[string]overnightAggregate,
	totalFocusSecs int64,
	explicitSensors bool,
	maxPairs int,
) ([]crossSensorPair, int) {
	if len(refs) < 2 {
		return nil, 0
	}
	metricIndices := []struct {
		idx  int
		name string
	}{
		{0, "temperature"},
		{1, "humidity"},
		{3, "dewPoint"},
	}

	var allPairs []crossSensorPair
	for i := 0; i < len(refs); i++ {
		for j := i + 1; j < len(refs); j++ {
			a, b := refs[i], refs[j]
			ga, okA := focusGrids[a.Mac]
			gb, okB := focusGrids[b.Mac]
			if !okA || !okB || len(ga.slots) == 0 || len(ga.slots) != len(gb.slots) {
				continue
			}
			inOut := (a.isIndoor() && b.isOutdoor()) || (a.isOutdoor() && b.isIndoor())
			for _, m := range metricIndices {
				var sharedSecs int64
				var xs, ys, diffs []float64
				var dx, dy []float64
				var prevX, prevY float64
				prevValid := false
				for k := range ga.slots {
					sa, sb := ga.slots[k].vals[m.idx], gb.slots[k].vals[m.idx]
					if sa.seconds > 0 && sb.seconds > 0 {
						sharedSecs += min(sa.seconds, sb.seconds)
						xs = append(xs, sa.mean)
						ys = append(ys, sb.mean)
						diffs = append(diffs, sa.mean-sb.mean)
						if prevValid {
							dx = append(dx, sa.mean-prevX)
							dy = append(dy, sb.mean-prevY)
						}
						prevX, prevY = sa.mean, sb.mean
						prevValid = true
					} else {
						prevValid = false
					}
				}
				overlapPct := round1(100 * float64(sharedSecs) / float64(max(int64(1), totalFocusSecs)))
				// Require meaningful overlapping coverage so unrelated windows are never compared.
				if len(xs) < 3 || overlapPct < 15.0 {
					continue
				}
				var sumD float64
				for _, d := range diffs {
					sumD += d
				}
				meanD := sumD / float64(len(diffs))
				var m2 float64
				for _, d := range diffs {
					m2 += (d - meanD) * (d - meanD)
				}
				sd := math.Sqrt(m2 / float64(len(diffs)))

				pair := crossSensorPair{
					SensorA:           a.ID,
					SensorB:           b.ID,
					MacA:              a.Mac,
					MacB:              b.Mac,
					Metric:            m.name,
					MeanDiff:          round2(meanD),
					DiffSD:            round2(sd),
					Correlation:       pearsonCorrelation(xs, ys),
					ChangeCorrelation: pearsonCorrelation(dx, dy),
					SharedSeconds:     sharedSecs,
					OverlapPct:        overlapPct,
					QualifyingSlots:   len(xs),
					IndoorOutdoor:     inOut,
				}

				// Baseline mean diff if overlapping baseline exists.
				if bga, ok1 := baseGrids[a.Mac]; ok1 {
					if bgb, ok2 := baseGrids[b.Mac]; ok2 && len(bga.slots) > 0 && len(bga.slots) == len(bgb.slots) {
						var bSum float64
						var bCnt int
						for k := range bga.slots {
							sa, sb := bga.slots[k].vals[m.idx], bgb.slots[k].vals[m.idx]
							if sa.seconds > 0 && sb.seconds > 0 {
								bSum += sa.mean - sb.mean
								bCnt++
							}
						}
						if bCnt >= 3 {
							bd := round2(bSum / float64(bCnt))
							pair.BaselineMeanDiff = &bd
						}
					}
				}

				// Compare qualifying overnight cooling rates for temperature.
				if m.idx == 0 {
					oa, ob := overnights[a.Mac], overnights[b.Mac]
					byDateB := map[string]overnightSummary{}
					for _, nb := range ob.Nights {
						if nb.Qualifying && nb.TempChange != nil {
							byDateB[nb.Date] = nb
						}
					}
					var nightDiffSum float64
					var sharedNights int
					for _, na := range oa.Nights {
						if na.Qualifying && na.TempChange != nil {
							if nb, ok := byDateB[na.Date]; ok {
								nightDiffSum += *na.TempChange - *nb.TempChange
								sharedNights++
							}
						}
					}
					if sharedNights > 0 {
						nd := round2(nightDiffSum / float64(sharedNights))
						pair.OvernightDiffChange = &nd
						pair.OvernightSharedNights = sharedNights
					}
				}

				// Bounded time-lag analysis on change series for temperature/humidity when sufficient slots exist.
				if (m.idx == 0 || m.idx == 1) && len(ga.slots) >= 12 && ga.step > 0 {
					if lagMin, lagR := bestSupportedLag(ga, gb, m.idx); lagR != nil {
						pair.BestLagMinutes = lagMin
						pair.BestLagCorrelation = lagR
					}
				}

				allPairs = append(allPairs, pair)
			}
		}
	}

	totalCount := len(allPairs)
	if maxPairs > 0 && len(allPairs) > maxPairs {
		// Prioritize indoor/outdoor pairs, temperature/humidity, high overlap, and strong differences.
		score := func(p crossSensorPair) float64 {
			s := math.Abs(p.MeanDiff)
			if p.Metric == "humidity" {
				s /= 4.0 // normalize percentage points vs °C
			}
			if p.IndoorOutdoor {
				s += 3.0
			}
			if explicitSensors {
				s += 1.0
			}
			if p.OvernightDiffChange != nil {
				s += math.Abs(*p.OvernightDiffChange)
			}
			if p.BaselineMeanDiff != nil {
				s += math.Abs(p.MeanDiff - *p.BaselineMeanDiff)
			}
			return s * (p.OverlapPct / 100.0)
		}
		slices.SortStableFunc(allPairs, func(a, b crossSensorPair) int {
			sa, sb := score(a), score(b)
			if sa != sb {
				if sa > sb {
					return -1
				}
				return 1
			}
			if a.SensorA != b.SensorA {
				return cmp.Compare(a.SensorA, b.SensorA)
			}
			if a.SensorB != b.SensorB {
				return cmp.Compare(a.SensorB, b.SensorB)
			}
			return cmp.Compare(a.Metric, b.Metric)
		})
		allPairs = allPairs[:maxPairs]
	}
	return allPairs, totalCount
}

// bestSupportedLag evaluates bounded candidate lags (up to +/-3 hours) on consecutive
// first differences. Positive lag means Sensor B responds after Sensor A.
// Suppresses lag when evidence is weak (|r| < 0.35) or not meaningfully stronger than lag 0.
func bestSupportedLag(ga, gb sensorGrid, metricIdx int) (*int, *float64) {
	n := len(ga.slots)
	maxLagSlots := min(12, int(3*3600/max(int64(1), ga.step)))
	if maxLagSlots < 1 || n < 12 {
		return nil, nil
	}
	// Compute first differences for each sensor.
	diffA := make([]*float64, n)
	diffB := make([]*float64, n)
	for i := 1; i < n; i++ {
		if ga.slots[i].vals[metricIdx].seconds > 0 && ga.slots[i-1].vals[metricIdx].seconds > 0 {
			d := ga.slots[i].vals[metricIdx].mean - ga.slots[i-1].vals[metricIdx].mean
			diffA[i] = &d
		}
		if gb.slots[i].vals[metricIdx].seconds > 0 && gb.slots[i-1].vals[metricIdx].seconds > 0 {
			d := gb.slots[i].vals[metricIdx].mean - gb.slots[i-1].vals[metricIdx].mean
			diffB[i] = &d
		}
	}
	corrAt := func(lag int) (*float64, int) {
		var xs, ys []float64
		for i := 1; i < n; i++ {
			j := i + lag
			if j < 1 || j >= n {
				continue
			}
			if diffA[i] != nil && diffB[j] != nil {
				xs = append(xs, *diffA[i])
				ys = append(ys, *diffB[j])
			}
		}
		if len(xs) < 8 {
			return nil, len(xs)
		}
		return pearsonCorrelation(xs, ys), len(xs)
	}
	zeroR, _ := corrAt(0)
	zeroAbs := 0.0
	if zeroR != nil {
		zeroAbs = math.Abs(*zeroR)
	}
	bestLag := 0
	var bestR *float64
	for lag := -maxLagSlots; lag <= maxLagSlots; lag++ {
		if lag == 0 {
			continue
		}
		r, _ := corrAt(lag)
		if r == nil {
			continue
		}
		if bestR == nil || math.Abs(*r) > math.Abs(*bestR) {
			bestLag = lag
			bestR = r
		}
	}
	if bestR == nil || math.Abs(*bestR) < 0.35 || math.Abs(*bestR) < zeroAbs+0.08 {
		return nil, nil
	}
	mins := int(int64(bestLag) * ga.step / 60)
	return &mins, bestR
}
