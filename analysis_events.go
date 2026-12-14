// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"math"
	"slices"
	"time"
)

// eventDetector implements the shared measurement-order event detection used by
// both Explore and AI analysis. It preserves cooldowns, detection before
// averaging, signed acceleration axes and gap handling.
type eventDetector struct {
	last      observation
	warm, dry []moment
	lastAlert map[string]int64
	onEvent   func(e event, prev, curr observation)
}

func newEventDetector(onEvent func(e event, prev, curr observation)) eventDetector {
	return eventDetector{
		last:      observation{point: point{Time: -1}},
		lastAlert: map[string]int64{},
		onEvent:   onEvent,
	}
}

func (d *eventDetector) emit(kind string, from, at int64, amount float64, prev, curr observation) bool {
	if previous, ok := d.lastAlert[kind]; ok && kind != "gap" && at-previous < 300 {
		return false
	}
	d.lastAlert[kind] = at
	if d.onEvent != nil {
		d.onEvent(event{Kind: kind, Start: from, Time: at, Amount: amount}, prev, curr)
	}
	return true
}

func (d *eventDetector) inspect(p observation, gap int64) bool {
	last := d.last
	if last.Time >= 0 && p.Time-last.Time > gap {
		d.emit("gap", last.Time, p.Time, float64(p.Time-last.Time), last, p)
		d.warm = nil
		d.dry = nil
		last = observation{}
	}
	d.warm = candidates(d.warm, moment{p.Time, p.Temperature})
	d.dry = candidates(d.dry, moment{p.Time, -p.Humidity})
	if delta := p.Temperature - d.warm[0].v; delta <= -2 && d.emit("cooling", d.warm[0].t, p.Time, delta, last, p) {
		d.warm = d.warm[len(d.warm)-1:]
	}
	if delta := p.Humidity + d.dry[0].v; delta >= 10 && d.emit("humidity", d.dry[0].t, p.Time, delta, last, p) {
		d.dry = d.dry[len(d.dry)-1:]
	}
	moved := false
	if p.complete() {
		current := p.frame()
		n := current.norm()
		if n < 0.8 || n > 1.2 {
			if !last.complete() || math.Abs(last.frame().norm()-1) <= 0.2 {
				moved = d.emit("motion", p.Time, p.Time, n, last, p)
			}
		} else if last.complete() {
			prev := last.frame()
			m := prev.norm()
			if m >= 0.85 && m <= 1.15 && n >= 0.85 && n <= 1.15 {
				cosine := (prev.X*current.X + prev.Y*current.Y + prev.Z*current.Z) / (m * n)
				angle := math.Acos(max(-1, min(1, cosine))) * 180 / math.Pi
				if angle >= 25 {
					moved = d.emit("rotation", prev.Time, p.Time, angle, last, p)
				}
			}
		}
	}
	d.last = p
	return moved
}

// detectedEvent extends event with recovery duration and local context for analysis.
type detectedEvent struct {
	event
	Period          int      `json:"period"` // 0 = focus, 1 = baseline
	PreLevel        *float64 `json:"preLevel,omitempty"`
	PeakLevel       *float64 `json:"peakLevel,omitempty"`
	RecoveryMinutes *float64 `json:"recoveryMinutes,omitempty"`
	AfterMovement   bool     `json:"afterMovement,omitempty"`
}

// eventTypeSummary summarizes all occurrences of one event kind for a sensor.
type eventTypeSummary struct {
	Kind                   string         `json:"kind"`
	FocusCount             int            `json:"focusCount"`
	BaselineCount          int            `json:"baselineCount"`
	FocusPerDay            float64        `json:"focusPerDay"`
	BaselinePerDay         *float64       `json:"baselinePerDay,omitempty"`
	AffectedDays           int            `json:"affectedDays"`
	TypicalHour            *int           `json:"typicalHour,omitempty"`
	MedianMagnitude        float64        `json:"medianMagnitude"`
	Largest                *detectedEvent `json:"largest,omitempty"`
	TypicalRecoveryMinutes *float64       `json:"typicalRecoveryMinutes,omitempty"`
	MovementFollowedEnvCnt int            `json:"movementFollowedEnvCount,omitempty"`
	RepresentativeEvents   []detectedEvent
}

// recoveryTracker tracks an open cooling or humidity event to determine when
// conditions return within 10% of the original excursion, sustained for 5 covered minutes.
type recoveryTracker struct {
	eventIdx      int
	kind          string
	preLevel      float64
	peakLevel     float64
	excursion     float64 // positive magnitude
	sustainedSecs int64
	inBandSince   int64
	resolved      bool
	aborted       bool
}

// detectSensorEvents runs the shared event detector across a sensor's ordered readings
// within a span and computes exact totals (without Explore's 200-event cap) plus recovery durations.
func detectSensorEvents(readings []observation, spanStart, spanEnd, now, gap int64, period int) []detectedEvent {
	var events []detectedEvent
	var open []*recoveryTracker
	lastMoveAt := int64(-1)

	d := newEventDetector(func(e event, prev, curr observation) {
		de := detectedEvent{event: e, Period: period}
		switch e.Kind {
		case "cooling":
			pre := curr.Temperature - e.Amount
			peak := curr.Temperature
			de.PreLevel = &pre
			de.PeakLevel = &peak
			if lastMoveAt >= 0 && e.Time-lastMoveAt <= 600 {
				de.AfterMovement = true
			}
			// Any open cooling recovery is interrupted by a subsequent cooling event.
			for _, tr := range open {
				if !tr.resolved && !tr.aborted && tr.kind == "cooling" {
					tr.aborted = true
				}
			}
			idx := len(events)
			events = append(events, de)
			if math.Abs(e.Amount) > 0 {
				open = append(open, &recoveryTracker{
					eventIdx:  idx,
					kind:      "cooling",
					preLevel:  pre,
					peakLevel: peak,
					excursion: math.Abs(e.Amount),
				})
			}
			return
		case "humidity":
			pre := curr.Humidity - e.Amount
			peak := curr.Humidity
			de.PreLevel = &pre
			de.PeakLevel = &peak
			if lastMoveAt >= 0 && e.Time-lastMoveAt <= 600 {
				de.AfterMovement = true
			}
			for _, tr := range open {
				if !tr.resolved && !tr.aborted && tr.kind == "humidity" {
					tr.aborted = true
				}
			}
			idx := len(events)
			events = append(events, de)
			if math.Abs(e.Amount) > 0 {
				open = append(open, &recoveryTracker{
					eventIdx:  idx,
					kind:      "humidity",
					preLevel:  pre,
					peakLevel: peak,
					excursion: math.Abs(e.Amount),
				})
			}
			return
		case "gap":
			// A reporting gap interrupts recovery attribution.
			for _, tr := range open {
				if !tr.resolved {
					tr.aborted = true
				}
			}
		case "motion", "rotation":
			lastMoveAt = e.Time
		}
		events = append(events, de)
	})

	var prevObs *observation
	for i := range readings {
		p := readings[i]
		if p.Time < spanStart {
			d.last.Time = p.Time
			if p.complete() {
				d.last = p
			}
			continue
		}
		if p.Time > spanEnd {
			break
		}
		// Advance recovery trackers using the previous reading's supported interval up to p.Time.
		if prevObs != nil {
			dt := p.Time - prevObs.Time
			if dt > gap {
				for _, tr := range open {
					if !tr.resolved {
						tr.aborted = true
					}
				}
			} else if dt > 0 {
				updateRecoveries(open, events, *prevObs, p.Time, dt)
			}
		}
		d.inspect(p, gap)
		obsCopy := p
		prevObs = &obsCopy
	}
	if prevObs != nil {
		until := min(spanEnd, min(now, prevObs.Time+gap))
		if until > prevObs.Time {
			updateRecoveries(open, events, *prevObs, until, until-prevObs.Time)
		}
		if endUntil := min(spanEnd, now); endUntil >= spanStart && endUntil-d.last.Time > gap && d.last.Time >= 0 {
			d.emit("gap", d.last.Time, endUntil, float64(endUntil-d.last.Time), d.last, observation{})
		}
	}
	return events
}

func updateRecoveries(open []*recoveryTracker, events []detectedEvent, held observation, segEnd, dt int64) {
	const sustainedTarget = int64(300) // 5 covered minutes
	for _, tr := range open {
		if tr.resolved || tr.aborted {
			continue
		}
		ev := &events[tr.eventIdx]
		if held.Time < ev.Time {
			continue
		}
		var val float64
		var recovered bool
		if tr.kind == "cooling" {
			val = held.Temperature
			recovered = val >= tr.preLevel-0.10*tr.excursion
		} else {
			val = held.Humidity
			recovered = val <= tr.preLevel+0.10*tr.excursion
		}
		if recovered {
			if tr.sustainedSecs == 0 {
				tr.inBandSince = held.Time
			}
			tr.sustainedSecs += dt
			if tr.sustainedSecs >= sustainedTarget {
				recMin := math.Round(float64(tr.inBandSince-ev.Time)/6.0) / 10.0
				if recMin < 0 {
					recMin = 0
				}
				ev.RecoveryMinutes = &recMin
				tr.resolved = true
			}
		} else {
			tr.sustainedSecs = 0
		}
	}
}

func summarizeEvents(focusEvents, baselineEvents []detectedEvent, focusCoveredSecs, baselineCoveredSecs int64, zone *time.Location) []eventTypeSummary {
	kinds := []string{"cooling", "humidity", "motion", "rotation", "gap"}
	byKindFocus := map[string][]detectedEvent{}
	byKindBase := map[string][]detectedEvent{}
	for _, e := range focusEvents {
		byKindFocus[e.Kind] = append(byKindFocus[e.Kind], e)
	}
	for _, e := range baselineEvents {
		byKindBase[e.Kind] = append(byKindBase[e.Kind], e)
	}
	var result []eventTypeSummary
	for _, kind := range kinds {
		fe := byKindFocus[kind]
		be := byKindBase[kind]
		if len(fe) == 0 && len(be) == 0 {
			continue
		}
		s := eventTypeSummary{
			Kind:          kind,
			FocusCount:    len(fe),
			BaselineCount: len(be),
		}
		if focusCoveredSecs > 0 {
			s.FocusPerDay = math.Round(float64(len(fe))*864000/float64(focusCoveredSecs)) / 10
		}
		if baselineCoveredSecs > 0 {
			rate := math.Round(float64(len(be))*864000/float64(baselineCoveredSecs)) / 10
			s.BaselinePerDay = &rate
		}
		if len(fe) > 0 {
			days := map[string]bool{}
			hours := [24]int{}
			mags := make([]float64, 0, len(fe))
			var recs []float64
			var largest *detectedEvent
			for i := range fe {
				e := &fe[i]
				lt := time.Unix(e.Time, 0).In(zone)
				days[lt.Format("2006-01-02")] = true
				hours[lt.Hour()]++
				mag := math.Abs(e.Amount)
				mags = append(mags, mag)
				if largest == nil || mag > math.Abs(largest.Amount) {
					cp := *e
					largest = &cp
				}
				if e.RecoveryMinutes != nil {
					recs = append(recs, *e.RecoveryMinutes)
				}
				if e.AfterMovement {
					s.MovementFollowedEnvCnt++
				}
			}
			s.AffectedDays = len(days)
			bestH, bestCnt := 0, 0
			for h, c := range hours {
				if c > bestCnt {
					bestH, bestCnt = h, c
				}
			}
			if bestCnt > 0 {
				s.TypicalHour = &bestH
			}
			slices.Sort(mags)
			s.MedianMagnitude = medianSorted(mags)
			s.Largest = largest
			if len(recs) > 0 {
				slices.Sort(recs)
				m := medianSorted(recs)
				s.TypicalRecoveryMinutes = &m
			}
			// Keep up to 3 representative events: largest + most recent + earliest distinct
			if largest != nil {
				s.RepresentativeEvents = append(s.RepresentativeEvents, *largest)
			}
			last := fe[len(fe)-1]
			if largest == nil || last.Time != largest.Time {
				s.RepresentativeEvents = append(s.RepresentativeEvents, last)
			}
		}
		result = append(result, s)
	}
	return result
}

func medianSorted(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}
