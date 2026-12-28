// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const (
	flatDaySpreadC    = 1.5
	referenceLoadKW   = 6.0
	peakMergeGapSlots = 1 // merge peaks separated by <= 15 minutes (1 quarter-hour slot)
)

var cheapestWindowDurations = []int{1, 2, 3, 4, 6}

type cheapestWindow struct {
	Hours        int     `json:"hours"`
	Start        int64   `json:"start"`
	End          int64   `json:"end"`
	AvgC         float64 `json:"avgC"`
	HorizonAvgC  float64 `json:"horizonAvgC"`
	Saving6kWEur float64 `json:"saving6kWEur"`
}

type coastAdvice struct {
	Mode          string   `json:"mode"`
	Message       string   `json:"message"`
	TCoastHours   *float64 `json:"tCoastHours"`
	EndIndoorC    *float64 `json:"endIndoorC"`
	PreheatDeltaC *float64 `json:"preheatDeltaC"`
	PreheatStart  *int64   `json:"preheatStart"`
	PreheatEnd    *int64   `json:"preheatEnd"`
	PreheatAvgC   *float64 `json:"preheatAvgC"`
	PreheatKWh    *float64 `json:"preheatKWh"`
	SavingEur     *float64 `json:"savingEur"`
}

type timingPeak struct {
	Start       int64        `json:"start"`
	End         int64        `json:"end"`
	DurationMin int          `json:"durationMin"`
	AvgC        float64      `json:"avgC"`
	MaxC        float64      `json:"maxC"`
	EstKWh      float64      `json:"estKWh"`
	AtStakeEur  float64      `json:"atStakeEur"`
	Coast       *coastAdvice `json:"coast"`
}

type timingAdvice struct {
	FlatDay            bool             `json:"flatDay"`
	FlatMessage        string           `json:"flatMessage"`
	HorizonAvgC        *float64         `json:"horizonAvgC"`
	HorizonMedianC     *float64         `json:"horizonMedianC"`
	Trailing30dMedianC *float64         `json:"trailing30dMedianC"`
	P10C               *float64         `json:"p10C"`
	P25C               *float64         `json:"p25C"`
	P75C               *float64         `json:"p75C"`
	P90C               *float64         `json:"p90C"`
	Windows            []cheapestWindow `json:"windows"`
	Peaks              []timingPeak     `json:"peaks"`
	CoastingStatus     string           `json:"coastingStatus"`
	TauHours           *float64         `json:"tauHours"`
	TauWarning         string           `json:"tauWarning"`
}

type timingInput struct {
	Now              int64
	Config           db.EnergyConfig
	Model            thermalModel
	Prices           []db.SpotPrice
	Forecast         []db.WeatherForecast
	SensorsReady     bool
	OutdoorTempNow   float64
	OutdoorLagNow    float64
	IndoorTempNow    float64
	ForecastIndoorC  *float64
	ForecastOccupied float64
	TauCheck         *tauCheck
}

// percentile computes a linear-interpolated percentile p in [0, 100] from a slice.
func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp) == 1 || p <= 0 {
		return cp[0]
	}
	if p >= 100 {
		return cp[len(cp)-1]
	}
	pos := (p / 100.0) * float64(len(cp)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return cp[lo]
	}
	frac := pos - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}

// classifyTier assigns "cheap", "normal", or "expensive" according to horizon quartiles and trailing 30d median.
func classifyTier(allInC, p25, p75, refMedian float64, flatDay bool) string {
	if flatDay {
		return "normal"
	}
	if allInC <= p25 && allInC < refMedian {
		return "cheap"
	}
	if allInC >= p75 && allInC > refMedian {
		return "expensive"
	}
	return "normal"
}

// coastDurationHours returns τ * ln((tIn - tOut) / (tFloor - tOut)).
// Returns (+Inf, true) if outdoor temperature is already at or above tFloor.
// Advice worth less than a cent is noise in the price and model estimates.
const minCoastSavingEur = 0.01

func coastDurationHours(tau, tIn, tOut, tFloor float64) (float64, bool) {
	if tau <= 0 || tIn <= tFloor {
		return 0, false
	}
	if tOut >= tFloor {
		return math.Inf(1), true
	}
	ratio := (tIn - tOut) / (tFloor - tOut)
	if ratio <= 1.0 {
		return 0, false
	}
	return tau * math.Log(ratio), true
}

// coastIndoorTemp predicts indoor temperature after durationHours with heating off.
func coastIndoorTemp(tIn0, tOut, durationHours, tau float64) float64 {
	if tau <= 0 || durationHours <= 0 {
		return tIn0
	}
	return tOut + (tIn0-tOut)*math.Exp(-durationHours/tau)
}

func helsinkiHHMM(ts int64) string {
	return time.Unix(ts, 0).In(helsinkiLoc).Format("15:04")
}

// buildTiming constructs quarter-hour timing slots from now to the last stored price,
// computes price tiers with the flat-day guard, finds cheapest windows, ranks peaks to avoid,
// and computes coasting / pre-heat advice when thermal capacity C is calibrated.
func buildTiming(in timingInput) ([]energyPriceSlot, *timingAdvice) {
	nowQ := (in.Now / 900) * 900
	var maxEnd int64
	var trailingPrices []float64
	thirtyDaysAgo := nowQ - 30*86400
	if in.Config.FixedPriceC.Valid {
		maxEnd = nowQ + 48*3600
	} else {
		for _, p := range in.Prices {
			if p.End > maxEnd {
				maxEnd = p.End
			}
			for q := max(p.Start, thirtyDaysAgo); q < min(p.End, nowQ); q += 900 {
				trailingPrices = append(trailingPrices, computePriceBreakdown(q, p.EurMwh, in.Config).AllInC)
			}
		}
	}

	advice := &timingAdvice{
		Windows:    []cheapestWindow{},
		Peaks:      []timingPeak{},
		TauHours:   in.Model.tauHours(),
		TauWarning: tauWarning(in),
	}
	advice.CoastingStatus = coastingStatus(in)

	if maxEnd <= nowQ {
		return []energyPriceSlot{}, advice
	}

	// Build contiguous quarter-hour horizon slots from nowQ to maxEnd (capped at 48h).
	limitEnd := min(maxEnd, nowQ+48*3600)
	maxHeat := nullFloatPtr(in.Config.MaxHeatKw)
	latPtr := nullFloatPtr(in.Config.Latitude)
	tInForecast := in.IndoorTempNow
	if in.ForecastIndoorC != nil {
		tInForecast = *in.ForecastIndoorC
	}
	lagOut := in.OutdoorLagNow
	if !in.SensorsReady {
		lagOut = 0
	}

	_, todayEnd := helsinkiDayBounds(time.Unix(in.Now, 0))
	stays := staysFromConfig(in.Config)
	slots := make([]energyPriceSlot, 0, (limitEnd-nowQ)/900)
	heat := make([]slotHeat, 0, (limitEnd-nowQ)/900)
	var shortfall float64
	allInVals := make([]float64, 0, (limitEnd-nowQ)/900)
	for q := nowQ; q < limitEnd; q += 900 {
		bd, source, ok := priceAt(in.Config, in.Prices, q)
		if !ok {
			continue
		}
		slot := energyPriceSlot{
			Source:    source,
			Start:     q,
			End:       q + 900,
			SpotInclC: bd.SpotInclC,
			MarginC:   bd.MarginC,
			TransferC: bd.TransferC,
			TaxC:      bd.TaxC,
			AllInC:    bd.AllInC,
			Tier:      "normal",
		}
		var heatKWh float64
		if in.SensorsReady {
			tOut := in.OutdoorTempNow
			src := "persistence"
			if len(in.Forecast) > 0 {
				if ft, okF := interpolateForecast(in.Forecast, q); okF {
					tOut = ft
					src = "forecast"
				}
			}
			if q > nowQ {
				lagOut = ewmaStep(lagOut, tOut, 0.25, in.Model.LagHours)
			}
			occ := in.ForecastOccupied
			if q >= todayEnd {
				tInForecast, occ = targetForDate(in.Config, stays, time.Unix(q, 0))
			}
			kw, heatKW := in.Model.predictCapped(powerInput{
				Timestamp: q,
				Tin:       tInForecast,
				ToutLag:   lagOut,
				DTinDt:    0,
				Latitude:  latPtr,
				Occupied:  occ,
				MaxHeatKW: maxHeat,
			}, &shortfall, 0.25)
			costEur := kw * 0.25 * bd.AllInC / 100.0
			heatKWh = heatKW * 0.25
			slot.TempC = floatPtr(tOut)
			slot.TempSource = src
			slot.EstKW = floatPtr(kw)
			slot.EstCostEur = floatPtr(costEur)
		}
		slots = append(slots, slot)
		heat = append(heat, slotHeat{kwh: heatKWh, holdC: heldIndoorC(tInForecast, shortfall, in.Model.CapacityKWhPerK)})
		allInVals = append(allInVals, bd.AllInC)
	}

	if len(slots) == 0 {
		return slots, advice
	}

	p10 := percentile(allInVals, 10)
	p25 := percentile(allInVals, 25)
	p50 := percentile(allInVals, 50)
	p75 := percentile(allInVals, 75)
	p90 := percentile(allInVals, 90)
	hAvg := meanSlice(allInVals)
	refMedian := p50
	if len(trailingPrices) >= 96 {
		refMedian = percentile(trailingPrices, 50)
		advice.Trailing30dMedianC = floatPtr(refMedian)
	} else {
		advice.Trailing30dMedianC = floatPtr(p50)
	}
	advice.HorizonAvgC = floatPtr(hAvg)
	advice.HorizonMedianC = floatPtr(p50)
	advice.P10C = floatPtr(p10)
	advice.P25C = floatPtr(p25)
	advice.P75C = floatPtr(p75)
	advice.P90C = floatPtr(p90)

	flatDay := (p90 - p10) < flatDaySpreadC
	advice.FlatDay = flatDay
	if flatDay {
		advice.FlatMessage = "Little to gain from shifting today"
	}
	for i := range slots {
		slots[i].Tier = classifyTier(slots[i].AllInC, p25, p75, refMedian, flatDay)
	}

	// 1. Cheapest contiguous window for each duration N in {1, 2, 3, 4, 6} hours.
	for _, h := range cheapestWindowDurations {
		if w, ok := findCheapestWindow(slots, h, hAvg); ok {
			advice.Windows = append(advice.Windows, w)
		}
	}

	// 2. Peaks to avoid (expensive runs merged across <= 15 min gaps, ranked by € at stake).
	if !flatDay {
		advice.Peaks = findTimingPeaks(slots, heat, p50, in)
	}
	return slots, advice
}

// findCheapestWindow finds the contiguous N-hour sliding window with minimum average all-in price.
func findCheapestWindow(slots []energyPriceSlot, hours int, horizonAvgC float64) (cheapestWindow, bool) {
	k := hours * 4
	if k <= 0 || len(slots) < k {
		return cheapestWindow{}, false
	}
	bestAvg := math.Inf(1)
	bestIdx := -1
	for i := 0; i <= len(slots)-k; i++ {
		// Verify contiguity (no missing 15-min gaps inside the window).
		if slots[i+k-1].End-slots[i].Start != int64(k)*900 {
			continue
		}
		var sum float64
		for j := i; j < i+k; j++ {
			sum += slots[j].AllInC
		}
		avg := sum / float64(k)
		if avg < bestAvg {
			bestAvg = avg
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return cheapestWindow{}, false
	}
	saving := max(0.0, referenceLoadKW*float64(hours)*(horizonAvgC-bestAvg)/100.0)
	return cheapestWindow{
		Hours:        hours,
		Start:        slots[bestIdx].Start,
		End:          slots[bestIdx+k-1].End,
		AvgC:         bestAvg,
		HorizonAvgC:  horizonAvgC,
		Saving6kWEur: saving,
	}, true
}

func findTimingPeaks(slots []energyPriceSlot, heat []slotHeat, horizonMedianC float64, in timingInput) []timingPeak {
	type span struct{ lo, hi int } // inclusive indices in slots
	var raw []span
	for i := 0; i < len(slots); i++ {
		if slots[i].Tier != "expensive" {
			continue
		}
		lo := i
		for i+1 < len(slots) && slots[i+1].Tier == "expensive" && slots[i+1].Start == slots[i].End {
			i++
		}
		raw = append(raw, span{lo, i})
	}
	if len(raw) == 0 {
		return []timingPeak{}
	}
	// Merge peaks separated by <= 15 minutes (at most 1 quarter-hour slot).
	merged := []span{raw[0]}
	for _, s := range raw[1:] {
		prev := &merged[len(merged)-1]
		gapSlots := s.lo - prev.hi - 1
		gapSec := slots[s.lo].Start - slots[prev.hi].End
		if gapSlots <= peakMergeGapSlots && gapSec <= 900 {
			prev.hi = s.hi
		} else {
			merged = append(merged, s)
		}
	}

	peaks := make([]timingPeak, 0, len(merged))
	for _, sp := range merged {
		var sumPrice, maxPrice, estKWh, atStake float64
		var tempSum float64
		tempN := 0
		count := sp.hi - sp.lo + 1
		for i := sp.lo; i <= sp.hi; i++ {
			sl := slots[i]
			sumPrice += sl.AllInC
			if i == sp.lo || sl.AllInC > maxPrice {
				maxPrice = sl.AllInC
			}
			qKWh := heat[i].kwh
			estKWh += qKWh
			if sl.AllInC > horizonMedianC {
				atStake += qKWh * (sl.AllInC - horizonMedianC) / 100.0
			}
			if sl.TempC != nil {
				tempSum += *sl.TempC
				tempN++
			}
		}
		avgPrice := sumPrice / float64(count)
		durMin := int((slots[sp.hi].End - slots[sp.lo].Start) / 60)
		peak := timingPeak{
			Start:       slots[sp.lo].Start,
			End:         slots[sp.hi].End,
			DurationMin: durMin,
			AvgC:        avgPrice,
			MaxC:        maxPrice,
			EstKWh:      estKWh,
			AtStakeEur:  atStake,
		}
		if coastingStatus(in) == "ready" {
			tOut := in.OutdoorTempNow
			if tempN > 0 {
				tOut = tempSum / float64(tempN)
			}
			peak.Coast = buildCoastAdvice(slots, heat, sp.lo, sp.hi, peak, tOut, horizonMedianC, in)
		}
		peaks = append(peaks, peak)
	}

	sort.SliceStable(peaks, func(i, j int) bool {
		if math.Abs(peaks[i].AtStakeEur-peaks[j].AtStakeEur) > 1e-9 {
			return peaks[i].AtStakeEur > peaks[j].AtStakeEur
		}
		if math.Abs(peaks[i].AvgC-peaks[j].AvgC) > 1e-9 {
			return peaks[i].AvgC > peaks[j].AvgC
		}
		return peaks[i].Start < peaks[j].Start
	})
	return peaks
}

// heldIndoorC is the indoor temperature the heating actually holds: below the
// target by the heat still owed under the cap, when heat storage is known.
func heldIndoorC(target, owedKWh float64, capKWhPerK *float64) float64 {
	if capKWhPerK == nil || *capKWhPerK <= 0 {
		return target
	}
	return target - owedKWh / *capKWhPerK
}

type slotHeat struct {
	kwh   float64
	holdC float64
}

func coastingStatus(in timingInput) string {
	switch {
	case in.Model.CapacityKWhPerK == nil || *in.Model.CapacityKWhPerK <= 0:
		return "needs_calibration"
	case !in.SensorsReady:
		return "no_sensors"
	case in.TauCheck == nil || in.TauCheck.EmpiricalTauHours == nil || in.TauCheck.Warning != "":
		return "unverified"
	}
	return "ready"
}

func tauWarning(in timingInput) string {
	if in.TauCheck != nil {
		return in.TauCheck.Warning
	}
	return ""
}

const maxPreheatDeltaC = 5.0

type preheatPlan struct {
	start, end int64
	avgC       float64
	deltaT     float64
	kwh        float64
	endIndoor  float64
	saving     float64
}

// preheatReach heats at the cap, beyond what holding the target needs, until the
// building is deltaT above it. It returns the rise reached and the extra energy bought.
func preheatReach(heat []slotHeat, capKW, uaKW, capKWhPerK, deltaT float64) (rise, kwh float64) {
	for _, h := range heat {
		loss := uaKW * rise * 0.25
		add := min(max(0, capKW*0.25-h.kwh), capKWhPerK*(deltaT-rise)+loss)
		rise += (add - loss) / capKWhPerK
		kwh += add
	}
	return rise, kwh
}

// bestPreheat picks the cheap pre-peak window whose pre-heat, within the heater cap,
// lets the building coast from the window's end through the peak above the comfort
// floor. Heat skipped from the window's end to the peak's end is weighed against the
// pre-heat and the reheat after the peak.
func bestPreheat(slots []energyPriceSlot, heat []slotHeat, lo, hi int, tOut, tau, fallbackC float64, in timingInput) (preheatPlan, bool) {
	if !in.Config.MaxHeatKw.Valid {
		return preheatPlan{}, false
	}
	capKW := in.Config.MaxHeatKw.Float64
	cCap := *in.Model.CapacityKWhPerK
	winHours := 3
	if lo < 12 {
		winHours = max(1, lo/4)
	}
	k := winHours * 4
	var best preheatPlan
	found := false
	for i := 0; i+k <= lo; i++ {
		if slots[i+k-1].End-slots[i].Start != int64(k)*900 || !allCheap(slots[i:i+k]) {
			continue
		}
		hold := heat[i+k-1].holdC
		winEnd := slots[i+k-1].End
		coastHours := float64(slots[hi].End-winEnd) / 3600
		target := tOut + (in.Config.ComfortFloor-tOut)*math.Exp(coastHours/tau)
		deltaT := math.Max(0.5, math.Ceil((target-hold)*2)/2)
		if deltaT > maxPreheatDeltaC {
			continue
		}
		rise, kwh := preheatReach(heat[i:i+k], capKW, in.Model.UAKWPerK, cCap, deltaT)
		if rise < deltaT-0.05 {
			continue
		}
		skippedEur, endIndoor := coastSkippedEur(slots[i+k:hi+1], heat[i+k:hi+1], hold+deltaT, tOut, tau, in.Config.ComfortFloor, in.Model.UAKWPerK)
		if endIndoor < in.Config.FrostFloor {
			continue
		}
		var avgC float64
		for _, sl := range slots[i : i+k] {
			avgC += sl.AllInC
		}
		avgC /= float64(k)
		saving := skippedEur - kwh*avgC/100 - reheatEur(slots, heat, hi, endIndoor, in, fallbackC)
		if saving >= minCoastSavingEur && (!found || saving > best.saving) {
			best = preheatPlan{start: slots[i].Start, end: winEnd, avgC: avgC, deltaT: deltaT, kwh: kwh, endIndoor: endIndoor, saving: saving}
			found = true
		}
	}
	return best, found
}

// coastSkippedEur steps the building through the slots with the heating off. Once
// it reaches the floor the heating holds it there, which needs less than holding
// the target. It returns the heat cost avoided and the indoor temperature at the end.
func coastSkippedEur(slots []energyPriceSlot, heat []slotHeat, tIn, tOut, tau, floor, uaKW float64) (eur, end float64) {
	decay := math.Exp(-0.25 / tau)
	for j, sl := range slots {
		next := tOut + (tIn-tOut)*decay
		var used float64
		if next < floor {
			next = floor
			used = max(0, heat[j].kwh-uaKW*(heat[j].holdC-next)*0.25)
		}
		eur += (heat[j].kwh - used) * sl.AllInC / 100
		tIn = next
	}
	return eur, tIn
}

// reheatEur is the extra cost of bringing the building from tIn back to the held
// target after slot `after`, at each quarter's price and within the heater cap.
// Below the target the building loses less heat, so part of the coasted heat is
// never bought back. Heat still owed at the end of the horizon costs fallbackC.
func reheatEur(slots []energyPriceSlot, heat []slotHeat, after int, tIn float64, in timingInput, fallbackC float64) float64 {
	c := *in.Model.CapacityKWhPerK
	capQ := math.Inf(1)
	if in.Config.MaxHeatKw.Valid {
		capQ = in.Config.MaxHeatKw.Float64 * 0.25
	}
	var eur float64
	deficit := heat[after].holdC - tIn
	for j := after + 1; j < len(slots) && slots[j].Start == slots[j-1].End && deficit > 0.01; j++ {
		deficit = heat[j].holdC - tIn
		lowerLoss := in.Model.UAKWPerK * max(0, deficit) * 0.25
		bought := min(capQ, max(0, heat[j].kwh-lowerLoss+c*deficit))
		tIn = min(heat[j].holdC, tIn+(bought-heat[j].kwh+lowerLoss)/c)
		eur += (bought - heat[j].kwh) * slots[j].AllInC / 100
		deficit = heat[j].holdC - tIn
	}
	return eur + c*max(0, deficit)*fallbackC/100
}

func allCheap(slots []energyPriceSlot) bool {
	for _, sl := range slots {
		if sl.Tier != "cheap" {
			return false
		}
	}
	return true
}

func buildCoastAdvice(
	slots []energyPriceSlot,
	heat []slotHeat,
	lo, hi int,
	peak timingPeak,
	tOut float64,
	horizonMedianC float64,
	in timingInput,
) *coastAdvice {
	tauPtr := in.Model.tauHours()
	if tauPtr == nil || *tauPtr <= 0 {
		return nil
	}
	tau := *tauPtr
	// Until a later peak the heating holds the target, or as close as the cap allows.
	tIn0 := heat[lo].holdC
	if lo == 0 {
		tIn0 = in.IndoorTempNow
	}
	comfort := in.Config.ComfortFloor
	peakHours := float64(peak.DurationMin) / 60.0
	peakRange := helsinkiHHMM(peak.Start) + "–" + helsinkiHHMM(peak.End)

	if tIn0 <= comfort {
		return &coastAdvice{
			Mode:    "unavailable",
			Message: fmt.Sprintf("Indoor %.1f °C is already at or below the comfort minimum (%.1f °C).", tIn0, comfort),
		}
	}

	tCoast, ok := coastDurationHours(tau, tIn0, tOut, comfort)
	if !ok {
		return &coastAdvice{
			Mode:    "unavailable",
			Message: "The building is already at the comfort minimum.",
		}
	}

	var tCoastPtr *float64
	if !math.IsInf(tCoast, 0) {
		tCoastPtr = floatPtr(tCoast)
	}

	skipped, endTemp := coastSkippedEur(slots[lo:hi+1], heat[lo:hi+1], tIn0, tOut, tau, comfort, in.Model.UAKWPerK)
	saving := skipped - reheatEur(slots, heat, hi, endTemp, in, horizonMedianC)
	if peakHours <= tCoast && saving >= minCoastSavingEur {
		return &coastAdvice{
			Mode:        "coast",
			Message:     fmt.Sprintf("Can coast through %s (indoor ≈ %.1f → %.1f °C). Saves ≈ €%.2f.", peakRange, tIn0, endTemp, saving),
			TCoastHours: tCoastPtr,
			EndIndoorC:  floatPtr(endTemp),
			SavingEur:   floatPtr(saving),
		}
	}

	if plan, ok := bestPreheat(slots, heat, lo, hi, tOut, tau, horizonMedianC, in); ok {
		preRange := helsinkiHHMM(plan.start) + "–" + helsinkiHHMM(plan.end)
		return &coastAdvice{
			Mode:          "preheat",
			Message:       fmt.Sprintf("Pre-heat +%.1f °C during %s (about %.1f kWh extra) to coast %s. Saves ≈ €%.2f after reheating.", plan.deltaT, preRange, plan.kwh, peakRange, plan.saving),
			TCoastHours:   tCoastPtr,
			EndIndoorC:    floatPtr(plan.endIndoor),
			PreheatDeltaC: floatPtr(plan.deltaT),
			PreheatStart:  int64Ptr(plan.start),
			PreheatEnd:    int64Ptr(plan.end),
			PreheatAvgC:   floatPtr(plan.avgC),
			PreheatKWh:    floatPtr(plan.kwh),
			SavingEur:     floatPtr(plan.saving),
		}
	}

	if saving < minCoastSavingEur {
		return &coastAdvice{
			Mode:    "unavailable",
			Message: "Heating after this peak costs about as much, so coasting through it would not save anything.",
		}
	}
	return &coastAdvice{
		Mode:        "partial",
		Message:     fmt.Sprintf("Can coast for about %.1f h of %s before reaching %.1f °C (saves ≈ €%.2f).", tCoast, peakRange, comfort, saving),
		TCoastHours: tCoastPtr,
		EndIndoorC:  floatPtr(comfort),
		SavingEur:   floatPtr(saving),
	}
}
