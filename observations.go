// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

func (a *app) stationTemperatures(ctx context.Context, cfg db.EnergyConfig, lo, hi int64) (map[int64]*float64, error) {
	if !cfg.ResolvedStation.Valid {
		return nil, nil
	}
	rows, err := a.StationHours(ctx, db.StationHoursParams{Station: cfg.ResolvedStation.Int64, Start: lo, Start_2: hi})
	if err != nil {
		return nil, err
	}
	out := make(map[int64]*float64, len(rows))
	for _, r := range rows {
		out[r.Start] = floatPtr(r.Temperature)
	}
	return out, nil
}

var (
	errNoNearbyStation = errors.New("no nearby FMI station reported temperatures")
	errStationGaps     = errors.New("FMI station history has gaps")
)

func (a *app) fmiRequest(ctx context.Context, query string, q url.Values) ([]byte, error) {
	q.Set("service", "WFS")
	q.Set("version", "2.0.0")
	q.Set("request", "getFeature")
	q.Set("storedquery_id", query)
	return a.fetchLimited(ctx, strings.TrimRight(a.fmiURL, "/")+"/wfs?"+q.Encode(), "application/xml")
}

func observationQuery(start, end int64) url.Values {
	return url.Values{"parameters": {"TA_PT1H_AVG"}, "starttime": {time.Unix(start+3600, 0).UTC().Format(time.RFC3339)}, "endtime": {time.Unix(end, 0).UTC().Format(time.RFC3339)}}
}

// The hourly simple query has no latlon selector or station identifiers.
// Discover reporting stations with the same parameter in time-value format.
func (a *app) nearestStation(ctx context.Context, lat, lon float64, end int64) (int64, error) {
	q := observationQuery(end-4*3600, end)
	const rad = math.Pi / 180
	span := 1 / math.Max(.1, math.Cos(lat*rad))
	q.Set("bbox", fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", lon-span, lat-1, lon+span, lat+1))
	body, err := a.fmiRequest(ctx, "fmi::observations::weather::hourly::timevaluepair", q)
	if err != nil {
		return 0, err
	}
	var fc struct {
		Stations []struct {
			ID       int64    `xml:"featureOfInterest>SF_SpatialSamplingFeature>sampledFeature>LocationCollection>member>Location>identifier"`
			Position string   `xml:"featureOfInterest>SF_SpatialSamplingFeature>shape>Point>pos"`
			Values   []string `xml:"result>MeasurementTimeseries>point>MeasurementTVP>value"`
		} `xml:"member>PointTimeSeriesObservation"`
	}
	if xml.Unmarshal(body, &fc) != nil {
		return 0, errors.New("invalid FMI station list")
	}
	best := math.Inf(1)
	var id int64
	for _, s := range fc.Stations {
		var y, x float64
		if _, err := fmt.Sscan(s.Position, &y, &x); err != nil || s.ID <= 0 || math.Abs(y) > 90 || math.Abs(x) > 180 {
			continue
		}
		d := math.Pow(math.Sin((y-lat)*rad/2), 2) + math.Cos(y*rad)*math.Cos(lat*rad)*math.Pow(math.Sin((x-lon)*rad/2), 2)
		for _, v := range s.Values {
			if t, e := strconv.ParseFloat(strings.TrimSpace(v), 64); e == nil && t >= -80 && t <= 70 && d < best {
				best, id = d, s.ID
			}
		}
	}
	if id == 0 {
		return 0, errNoNearbyStation
	}
	return id, nil
}

// fetchStationChunk returns how many hours FMI reported and how many stored values changed.
func (a *app) fetchStationChunk(ctx context.Context, id, lo, hi int64) (int, int64, error) {
	q := observationQuery(lo, hi)
	q.Set("fmisid", strconv.FormatInt(id, 10))
	body, err := a.fmiRequest(ctx, "fmi::observations::weather::hourly::simple", q)
	if err != nil {
		return 0, 0, err
	}
	var fc struct {
		XMLName xml.Name
		Rows    []struct {
			Time  string `xml:"Time"`
			Name  string `xml:"ParameterName"`
			Value string `xml:"ParameterValue"`
		} `xml:"member>BsWfsElement"`
	}
	if xml.Unmarshal(body, &fc) != nil {
		return 0, 0, errors.New("invalid FMI observation XML")
	}
	rows := map[int64]float64{}
	for _, r := range fc.Rows {
		if !strings.EqualFold(strings.TrimSpace(r.Name), "TA_PT1H_AVG") {
			continue
		}
		ts, e := time.Parse(time.RFC3339, strings.TrimSpace(r.Time))
		start := ts.Unix() - 3600
		temp, parseErr := strconv.ParseFloat(strings.TrimSpace(r.Value), 64)
		if e != nil || start%3600 != 0 || start < lo || start >= hi || parseErr != nil || !isFinite(temp) || temp < -80 || temp > 70 {
			continue
		}
		rows[start] = temp
	}
	if len(rows) == 0 {
		if fc.XMLName.Local == "FeatureCollection" || fc.XMLName.Local == "collection" {
			return 0, 0, nil
		}
		return 0, 0, errors.New("no valid hourly observations from FMI")
	}
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	queries := a.WithTx(tx)
	var changed int64
	for start, t := range rows {
		n, err := queries.SaveObservation(ctx, db.SaveObservationParams{Station: id, Start: start, Temperature: t})
		if err != nil {
			return 0, 0, err
		}
		changed += n
	}
	return len(rows), changed, tx.Commit()
}

// refreshObservations reports whether any new observations were stored, even when a later fetch fails.
func (a *app) refreshObservations(ctx context.Context, cfg db.EnergyConfig) (bool, error) {
	end := a.now().UTC().Truncate(time.Hour).Unix()
	id := cfg.ResolvedStation.Int64
	if id == 0 {
		found, err := a.nearestStation(ctx, cfg.Latitude.Float64, cfg.Longitude.Float64, end-3600)
		if err != nil {
			return false, err
		}
		n, err := a.SetResolvedStation(ctx, db.SetResolvedStationParams{
			ResolvedStation: ptrNullInt(&found),
			Gateway:         cfg.Gateway,
			Latitude:        cfg.Latitude,
			Longitude:       cfg.Longitude,
		})
		if err != nil || n == 0 {
			return false, err
		}
		id = found
	}
	meters, err := a.MeterImports(ctx, cfg.Gateway)
	if err != nil {
		return false, err
	}
	changed := false
	defer func() {
		if changed {
			a.notify()
		}
	}()
	var failure error
	fetch := func(lo, hi int64) {
		existing, err := a.StationHours(ctx, db.StationHoursParams{Station: id, Start: lo, Start_2: hi})
		if err != nil {
			failure = err
			return
		}
		// Stations miss the odd hour for good. Accept settled chunks at 97%
		// coverage so those gaps neither refetch nor warn on every poll.
		expected := (hi - lo) / 3600
		settled := hi < end-2*86400
		if int64(len(existing)) >= expected || settled && int64(len(existing))*100 >= expected*97 {
			return
		}
		chunk := [3]int64{id, lo, hi}
		a.energyMu.Lock()
		patchy := settled && a.energy.patchyChunks[chunk]
		a.energyMu.Unlock()
		if patchy {
			failure = errStationGaps
			return
		}
		n, stored, err := a.fetchStationChunk(ctx, id, lo, hi)
		if err != nil {
			failure = err
			return
		}
		if stored > 0 {
			changed = true
			a.invalidatePickChecksForStation(id)
		}
		if int64(n)*100 < expected*97 {
			failure = errStationGaps
			if settled {
				a.energyMu.Lock()
				if a.energy.patchyChunks == nil {
					a.energy.patchyChunks = map[[3]int64]bool{}
				}
				a.energy.patchyChunks[chunk] = true
				a.energyMu.Unlock()
			}
		}
	}
	fetch(end-48*3600, end)
	for _, imp := range meters {
		last := min(end, (imp.LastTs+3599)/3600*3600)
		for lo := imp.FirstTs / 3600 * 3600; lo < last; lo += 30 * 86400 {
			if ctx.Err() != nil {
				return changed, ctx.Err()
			}
			fetch(lo, min(lo+30*86400, last))
		}
	}
	return changed, failure
}
