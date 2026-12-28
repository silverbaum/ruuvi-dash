// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const (
	pickWindow     = 30 * 86400
	pickRecent     = 3 * 86400
	minPickDays    = 7
	minStationHrs  = 48
	minCheckHours  = 48
	pickUndecided  = ""
	pickOutdoor    = "outdoor"
	pickIndoor     = "indoor"
	pickOther      = "other"
	nameSheltered  = "sheltered" // may be outdoors or glazed, only the readings can tell
	coldDay        = 5.0
	minColdDays    = 5
	maxOutdoorDiff = 6.0
)

// sensorSet is the outdoor sensor and the indoor sensors in use.
type sensorSet struct {
	outdoor string
	indoor  []string
}

func (s sensorSet) role(mac string) string {
	switch {
	case mac == s.outdoor:
		return pickOutdoor
	case slices.Contains(s.indoor, mac):
		return pickIndoor
	}
	return ""
}

// visible drops hidden sensors, which fits and reports must never read.
func (s sensorSet) visible(sensors []db.Sensor) sensorSet {
	var out sensorSet
	for _, sn := range sensors {
		if sn.Hidden {
			continue
		}
		switch s.role(sn.Mac) {
		case pickOutdoor:
			out.outdoor = sn.Mac
		case pickIndoor:
			out.indoor = append(out.indoor, sn.Mac)
		}
	}
	return out
}

// key identifies the set regardless of sensor order.
func (s sensorSet) key() string {
	indoor := slices.Sorted(slices.Values(s.indoor))
	return s.outdoor + "|" + strings.Join(indoor, " ")
}

func manualIndoor(cfg db.EnergyConfig) []string {
	var macs []string
	if cfg.IndoorSensors.Valid {
		_ = json.Unmarshal([]byte(cfg.IndoorSensors.String), &macs)
	}
	return macs
}

// chosenSensors combines manual choices with the saved automatic picks.
// Only a manual choice can include a hidden sensor.
func chosenSensors(cfg db.EnergyConfig, sensors []db.Sensor) sensorSet {
	var set sensorSet
	manual := manualIndoor(cfg)
	for _, sn := range sensors {
		if cfg.OutdoorSensor.Valid {
			if sn.Mac == cfg.OutdoorSensor.String {
				set.outdoor = sn.Mac
			}
		} else if sn.Pick == pickOutdoor && !sn.Hidden && !slices.Contains(manual, sn.Mac) {
			set.outdoor = sn.Mac
		}
	}
	for _, sn := range sensors {
		if sn.Mac == set.outdoor {
			continue
		}
		if cfg.IndoorSensors.Valid && slices.Contains(manual, sn.Mac) ||
			!cfg.IndoorSensors.Valid && sn.Pick == pickIndoor && !sn.Hidden {
			set.indoor = append(set.indoor, sn.Mac)
		}
	}
	return set
}

func loadSensorSet(ctx context.Context, q *db.Queries, gateway string) (sensorSet, []db.Sensor, error) {
	cfg, err := loadEnergyConfig(ctx, q, gateway)
	if err != nil {
		return sensorSet{}, nil, err
	}
	sensors, err := q.SensorsByGateway(ctx, gateway)
	if err != nil {
		return sensorSet{}, nil, err
	}
	return chosenSensors(cfg, sensors), sensors, nil
}

var nameWords = []struct{ kind, words string }{
	{pickOther, "jääkaap fridge refriger pakast freezer kellari cellar sauna talli garage varasto shed storage kasvihuon greenhouse"},
	{pickOutdoor, "ulkona ulkoilma ulkolämp outside outdoor piha yard garden"},
	{nameSheltered, "parvek balcon kuisti veranda porch terass terrace patio"},
	{pickIndoor, "olohuon makuuhuon työhuon lastenhuon kylpyhuon keitti kitchen bedroom living bathroom office nursery eteinen hallway toilet indoor sisällä"},
}

// nameKind reads what a name says about the place, or "" when it says nothing.
// "Balcony door" and "Kitchen window" can be on either side.
func nameKind(name string) string {
	name = strings.ToLower(name)
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune(" -_/,.()", r) }) {
		if strings.HasSuffix(word, "ovi") || strings.HasPrefix(word, "door") || strings.Contains(word, "window") || strings.Contains(word, "ikkuna") {
			return ""
		}
	}
	for _, k := range nameWords {
		for word := range strings.FieldsSeq(k.words) {
			if strings.Contains(name, word) {
				return k.kind
			}
		}
	}
	return ""
}

type pickCandidate struct {
	mac, name, pick, ownership string
	hours                      map[int64]float64 // hourly means keyed by the start of the hour
}

// temperatureTraits describes how a sensor's hourly temperatures behave.
type temperatureTraits struct {
	hours       int
	days        map[int64]float64 // daily means
	median, p99 float64
	dayChange   float64 // median change between consecutive daily means
	dayRange    float64 // median daily high minus low
}

func traits(hours map[int64]float64, from int64) temperatureTraits {
	t := temperatureTraits{days: map[int64]float64{}}
	byDay := map[int64][]float64{}
	var all []float64
	for h, v := range hours {
		if h >= from {
			all = append(all, v)
			byDay[h/86400] = append(byDay[h/86400], v)
		}
	}
	t.hours = len(all)
	if len(all) == 0 {
		return t
	}
	t.median, t.p99 = medianFloat(all), percentile(all, 99)
	var ranges, changes []float64
	for d, v := range byDay {
		if len(v) < 12 {
			continue
		}
		t.days[d] = meanSlice(v)
		ranges = append(ranges, slices.Max(v)-slices.Min(v))
	}
	for d, v := range t.days {
		if prev, ok := t.days[d-1]; ok {
			changes = append(changes, math.Abs(v-prev))
		}
	}
	if len(ranges) > 0 {
		t.dayRange = medianFloat(ranges)
	}
	if len(changes) > 0 {
		t.dayChange = medianFloat(changes)
	}
	return t
}

func (t temperatureTraits) enough() bool { return len(t.days) >= minPickDays }

// steadyRoom reports temperatures that only a heated room has in cold weather.
func (t temperatureTraits) steadyRoom() bool {
	return t.hours >= minCheckHours && t.median > 15 && t.median < 28 && t.dayRange < 2.5 && t.dayChange < 0.8
}

// follows is the share of day-to-day outdoor changes that a sensor repeats.
func (t temperatureTraits) follows(outdoor map[int64]float64) float64 {
	var cross, square float64
	for d, v := range t.days {
		prev, ok1 := t.days[d-1]
		o, ok2 := outdoor[d]
		po, ok3 := outdoor[d-1]
		if ok1 && ok2 && ok3 {
			cross += (v - prev) * (o - po)
			square += (o - po) * (o - po)
		}
	}
	if square == 0 {
		return 0
	}
	return cross / square
}

// stationDiffs returns the differences to the weather station from a given time.
func stationDiffs(hours, station map[int64]float64, from int64) []float64 {
	var out []float64
	for h, v := range hours {
		if s, ok := station[h]; ok && h >= from {
			out = append(out, math.Abs(v-s))
		}
	}
	return out
}

// silent reports no readings in the last three days, as with a flat battery.
func (c pickCandidate) silent(now int64) bool {
	for h := range c.hours {
		if h >= now-pickRecent {
			return false
		}
	}
	return true
}

// stillFits checks a saved pick against the last three days only, so a moved
// sensor is noticed while ordinary weather and empty homes change nothing.
func stillFits(c pickCandidate, station map[int64]float64, now int64) bool {
	recent := traits(c.hours, now-pickRecent)
	if recent.hours < minCheckHours {
		return true
	}
	switch c.pick {
	case pickOutdoor:
		if diffs := stationDiffs(c.hours, station, now-pickRecent); len(diffs) >= minStationHrs {
			return medianFloat(diffs) <= maxOutdoorDiff
		}
		return !recent.steadyRoom()
	case pickIndoor:
		return recent.median > 2 && recent.median < 32
	}
	return true
}

// guessPicks keeps picks that still fit and decides the rest where names and
// readings are clear. Everything else stays undecided.
func guessPicks(candidates []pickCandidate, station map[int64]float64, now int64) map[string]string {
	picks := make(map[string]string, len(candidates))
	kinds := make(map[string]string, len(candidates))
	outdoor, silent := "", ""
	moved := map[string]bool{}
	for _, c := range candidates {
		kinds[c.mac] = nameKind(c.name)
		picks[c.mac] = c.pick
		if !stillFits(c, station, now) {
			picks[c.mac] = pickUndecided
			moved[c.mac] = true
		} else if c.pick == pickOutdoor && c.silent(now) {
			silent = c.mac
		} else if c.pick == pickOutdoor {
			outdoor = c.mac
		}
	}
	data := make(map[string]temperatureTraits, len(candidates))
	for _, c := range candidates {
		from := now - pickWindow
		if moved[c.mac] {
			from = now - pickRecent
		}
		data[c.mac] = traits(c.hours, from)
	}

	// A sensor left out earlier may step in when there is no outdoor sensor.
	// A silent one only gives way to a sensor that still reports.
	if outdoor == "" {
		best, bestNamed, bestLive := math.Inf(1), false, false
		for _, c := range candidates {
			t, kind := data[c.mac], kinds[c.mac]
			if picks[c.mac] == pickIndoor || t.hours == 0 || kind == pickOther || kind == pickIndoor {
				continue
			}
			live := !c.silent(now)
			if c.mac == silent || silent != "" && !live {
				continue
			}
			// A sensor may only return after its latest readings fit again.
			c.pick = pickOutdoor
			if !stillFits(c, station, now) {
				continue
			}
			named := kind == pickOutdoor
			diffs := stationDiffs(c.hours, station, now-pickWindow)
			var score float64
			if len(diffs) >= minStationHrs {
				for _, d := range diffs {
					score += d * d
				}
				score = math.Sqrt(score / float64(len(diffs)))
				if named && score >= 4 || !named && (score >= 3 || !t.enough()) {
					continue
				}
			} else {
				// Without a station only a clear name can prove a sensor is outdoors.
				if !named || t.steadyRoom() || t.enough() && t.dayChange < 0.5 && t.dayRange < 1.5 {
					continue
				}
				score = t.median
			}
			better := score < best
			if named != bestNamed {
				better = named
			}
			if live != bestLive {
				better = live
			}
			if better {
				outdoor, best, bestNamed, bestLive = c.mac, score, named, live
			}
		}
		if outdoor == "" {
			outdoor = silent
		} else if silent != "" {
			picks[silent] = pickOther
		}
		if outdoor != "" {
			picks[outdoor] = pickOutdoor
		}
	}

	reference := data[outdoor].days
	if outdoor == "" {
		reference = traits(station, now-pickWindow).days
	}
	for _, c := range candidates {
		if picks[c.mac] != pickUndecided {
			continue
		}
		t := data[c.mac]
		// Only days with readings from both sides show how it behaves in the cold.
		var cold []float64
		for d, v := range reference {
			if own, ok := t.days[d]; ok && v < coldDay {
				cold = append(cold, own)
			}
		}
		follows := 0.0
		if t.enough() {
			follows = t.follows(reference)
		}
		switch kind := kinds[c.mac]; {
		case kind == pickOther:
			picks[c.mac] = pickOther
		case t.hours == 0:
		case kind == pickIndoor:
			if t.median > 7 && t.median < 30 && t.p99 < 45 && follows < 0.4 {
				picks[c.mac] = pickIndoor
			}
		case kind == pickOutdoor || kind == nameSheltered:
			if outdoor != "" {
				picks[c.mac] = pickOther
			}
		case !t.enough() || len(reference) < minPickDays:
		// Rooms and unheated spaces look alike in warm weather.
		case len(cold) >= minColdDays && medianFloat(cold) > 15 && t.median > 15 && t.median < 28 && t.p99 < 40 && follows < 0.25 && t.dayChange < 0.8:
			picks[c.mac] = pickIndoor
		case t.median < 7 || t.p99 >= 45 || len(cold) >= minColdDays && follows > 0.5:
			picks[c.mac] = pickOther
		}
	}
	return picks
}

// Only the scan schedule is cached. Picks themselves live in SQLite.
type pickCheck struct {
	at      int64
	station sql.NullInt64
	sensors [][3]string
}

const pickCheckInterval = 6 * 3600

// refreshPicks updates the saved automatic picks per gateway and reports whether any changed.
func (a *app) refreshPicks(ctx context.Context) (bool, error) {
	a.pickMu.Lock()
	defer a.pickMu.Unlock()
	now := a.now().Unix()
	gateways, err := a.Gateways(ctx)
	if err != nil {
		return false, err
	}
	sensors, err := a.Sensors(ctx)
	if err != nil {
		return false, err
	}
	ids := make(map[string]int64, len(gateways))
	for _, g := range gateways {
		ids[g.Mac] = g.ID
	}
	checks := make(map[int64]pickCheck, len(gateways))
	byGateway := map[string][]pickCandidate{}
	var gwOrder []string
	for _, sn := range sensors {
		if sn.Hidden {
			continue
		}
		if ids[sn.Gateway] == 0 {
			continue
		}
		if _, ok := byGateway[sn.Gateway]; !ok {
			gwOrder = append(gwOrder, sn.Gateway)
		}
		byGateway[sn.Gateway] = append(byGateway[sn.Gateway], pickCandidate{mac: sn.Mac, name: sn.Name, pick: sn.Pick, ownership: sn.Ownership})
	}
	type pickUpdate struct {
		mac, name, pick, ownership string
	}
	var updates []pickUpdate
	for _, gw := range gwOrder {
		candidates := byGateway[gw]
		cfg, err := loadEnergyConfig(ctx, a.Queries, gw)
		if err != nil {
			return false, err
		}
		id := ids[gw]
		next := pickCheck{at: now, station: cfg.ResolvedStation}
		for _, c := range candidates {
			next.sensors = append(next.sensors, [3]string{c.mac, c.name, c.ownership})
		}
		prev, ok := a.pickChecks[id]
		if ok && now >= prev.at && now-prev.at < pickCheckInterval &&
			prev.station == next.station && slices.Equal(prev.sensors, next.sensors) {
			checks[id] = prev
			continue
		}
		checks[id] = next
		settled, spare := true, false
		for _, c := range candidates {
			settled = settled && c.pick != pickUndecided
			kind := nameKind(c.name)
			spare = spare || c.pick == pickOther && kind != pickOther && kind != pickIndoor
		}
		load := func(window int64) (map[int64]float64, error) {
			for i := range candidates {
				hours, err := a.roleTempBuckets(ctx, []string{candidates[i].mac}, now-window, now+1, 3600)
				if err != nil {
					return nil, err
				}
				candidates[i].hours = hours
			}
			observed, err := a.stationTemperatures(ctx, cfg, now-window, now+1)
			if err != nil {
				return nil, err
			}
			station := make(map[int64]float64, len(observed))
			for h, v := range observed {
				station[h] = *v
			}
			return station, nil
		}
		if settled {
			station, err := load(pickRecent)
			if err != nil {
				return false, err
			}
			outdoor := slices.ContainsFunc(candidates, func(c pickCandidate) bool { return c.pick == pickOutdoor && !c.silent(now) })
			if (outdoor || !spare) && !slices.ContainsFunc(candidates, func(c pickCandidate) bool { return !stillFits(c, station, now) }) {
				continue
			}
		}
		station, err := load(pickWindow)
		if err != nil {
			return false, err
		}
		picks := guessPicks(candidates, station, now)
		for _, c := range candidates {
			if picks[c.mac] != c.pick {
				updates = append(updates, pickUpdate{ownership: c.ownership, mac: c.mac, name: c.name, pick: picks[c.mac]})
			}
		}
	}
	if len(updates) == 0 {
		a.pickChecks = checks
		return false, nil
	}
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	changed := false
	for _, u := range updates {
		// Skip a sensor that was renamed, moved, replaced or hidden meanwhile.
		n, err := q.SetPick(ctx, db.SetPickParams{Ownership: u.ownership, Pick: u.pick, Mac: u.mac, Name: u.name})
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	a.pickChecks = checks
	return changed, nil
}

// updatePicks refreshes the picks where a failure must not fail the caller.
// The energy poller tries again within 15 minutes.
func (a *app) updatePicks(ctx context.Context) bool {
	changed, err := a.refreshPicks(ctx)
	if err != nil {
		log.Printf("sensor picks: %v", err)
	}
	return changed
}

func (a *app) invalidatePickChecksForStation(stationID int64) {
	a.pickMu.Lock()
	defer a.pickMu.Unlock()
	maps.DeleteFunc(a.pickChecks, func(_ int64, c pickCheck) bool {
		return c.station.Valid && c.station.Int64 == stationID
	})
}

// manualSensors validates the choices in an energy settings request for one gateway.
func manualSensors(ctx context.Context, q *db.Queries, gateway string, body energyConfigJSON, old db.EnergyConfig) (outdoor, indoor sql.NullString, err error) {
	outdoor, indoor = old.OutdoorSensor, old.IndoorSensors
	if !body.OutdoorSensor.Set && !body.IndoorSensors.Set {
		return outdoor, indoor, nil
	}
	sensors, err := q.Sensors(ctx)
	if err != nil {
		return outdoor, indoor, err
	}
	byMac := make(map[string]db.Sensor, len(sensors))
	for _, s := range sensors {
		byMac[s.Mac] = s
	}
	checkOwner := func(mac, kind string) error {
		sn, ok := byMac[mac]
		if !ok {
			return problem{400, "Unknown " + kind + " sensor"}
		}
		if sn.Gateway != gateway {
			return problem{400, "Sensor belongs to another gateway"}
		}
		return nil
	}
	if body.OutdoorSensor.Set {
		mac := body.OutdoorSensor.Value
		if mac != "" {
			if err := checkOwner(mac, "outdoor"); err != nil {
				return outdoor, indoor, err
			}
		}
		outdoor = sql.NullString{String: mac, Valid: body.OutdoorSensor.Valid}
	}
	if body.IndoorSensors.Set {
		indoor = sql.NullString{}
		if body.IndoorSensors.Valid {
			macs := slices.Compact(slices.Sorted(slices.Values(body.IndoorSensors.Value)))
			for _, mac := range macs {
				if err := checkOwner(mac, "indoor"); err != nil {
					return outdoor, indoor, err
				}
			}
			raw, _ := json.Marshal(macs)
			if len(macs) == 0 {
				raw = []byte("[]")
			}
			indoor = sql.NullString{String: string(raw), Valid: true}
		}
	}
	if outdoor.String != "" && slices.Contains(manualIndoor(db.EnergyConfig{IndoorSensors: indoor}), outdoor.String) {
		return outdoor, indoor, problem{400, "A sensor can't be both outdoor and indoor"}
	}
	return outdoor, indoor, nil
}

func removeChosenSensorFromConfig(ctx context.Context, q *db.Queries, cfg db.EnergyConfig, mac string) error {
	changed := false
	if cfg.OutdoorSensor.Valid && cfg.OutdoorSensor.String == mac {
		cfg.OutdoorSensor = sql.NullString{}
		changed = true
	}
	if macs := manualIndoor(cfg); slices.Contains(macs, mac) {
		macs = slices.DeleteFunc(macs, func(m string) bool { return m == mac })
		raw, _ := json.Marshal(macs)
		cfg.IndoorSensors = sql.NullString{String: string(raw), Valid: len(macs) > 0}
		changed = true
	}
	if !changed {
		return nil
	}
	return q.SetChosenSensors(ctx, db.SetChosenSensorsParams{
		OutdoorSensor: cfg.OutdoorSensor,
		IndoorSensors: cfg.IndoorSensors,
		Gateway:       cfg.Gateway,
	})
}

// forgetChosenSensorInGateway drops a sensor from a specific gateway's manual choices.
func forgetChosenSensorInGateway(ctx context.Context, q *db.Queries, gateway, mac string) error {
	cfg, err := q.EnergyConfig(ctx, gateway)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return removeChosenSensorFromConfig(ctx, q, cfg, mac)
}

// forgetChosenSensor returns a choice to automatic when its last sensor is forgotten.
func forgetChosenSensor(ctx context.Context, q *db.Queries, mac string) error {
	configs, err := q.AllEnergyConfigs(ctx)
	if err != nil {
		return err
	}
	for _, cfg := range configs {
		if err := removeChosenSensorFromConfig(ctx, q, cfg, mac); err != nil {
			return err
		}
	}
	return nil
}
