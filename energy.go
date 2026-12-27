// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const (
	defaultEleringURL      = "https://dashboard.elering.ee"
	defaultPorssisahkoURL  = "https://api.porssisahko.net"
	defaultFMIURL          = "https://opendata.fmi.fi"
	energyMaxBodyBytes     = 1 << 20 // 1 MiB
	seedBaseKW             = 0.35
	seedUAKWPerK           = 0.198
	defaultOccupiedTempC   = 20.0
	defaultUnoccupiedTempC = 14.0
)

var helsinkiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		panic("failed to load Europe/Helsinki timezone: " + err.Error())
	}
	return loc
}()

// finlandVAT255Start is 2024-09-01T00:00:00+03:00 (Europe/Helsinki), when Finland's
// standard VAT increased from 24% to 25.5%.
var finlandVAT255Start = time.Date(2024, time.September, 1, 0, 0, 0, 0, helsinkiLoc).Unix()

type gatewayEnergyState struct {
	observationError string
	lastForecastErr  string
	lastForecastLat  float64
	lastForecastLon  float64
	hasForecastPos   bool
}

type priceFeedState struct {
	primary   string
	failures  int
	lastError string
}

type energyRuntime struct {
	prices    map[string]priceFeedState
	byGateway map[string]*gatewayEnergyState
	// Settled station months fetched once with gaps; refetching them every poll
	// cannot fill an outage.
	patchyChunks map[[3]int64]bool
}

func (e *energyRuntime) gatewayState(gw string) *gatewayEnergyState {
	if e.byGateway == nil {
		e.byGateway = map[string]*gatewayEnergyState{}
	}
	st := e.byGateway[gw]
	if st == nil {
		st = &gatewayEnergyState{}
		e.byGateway[gw] = st
	}
	return st
}

func (a *app) adoptGatewayEnergyState(mac string) {
	a.energyMu.Lock()
	defer a.energyMu.Unlock()
	if a.energy.byGateway == nil {
		return
	}
	if st, ok := a.energy.byGateway[""]; ok {
		if _, exists := a.energy.byGateway[mac]; !exists {
			a.energy.byGateway[mac] = st
		}
		delete(a.energy.byGateway, "")
	}
}

func (a *app) dropGatewayEnergyState(mac string) {
	a.energyMu.Lock()
	defer a.energyMu.Unlock()
	delete(a.energy.byGateway, mac)
}

func defaultEnergyConfig(gateway string) db.EnergyConfig {
	return db.EnergyConfig{
		Gateway:           gateway,
		Area:              "FI",
		VatPercent:        25.5,
		ComfortFloor:      10,
		FrostFloor:        5,
		OccupiedTempC:     defaultOccupiedTempC,
		UnoccupiedTempC:   defaultUnoccupiedTempC,
		PlannedStays:      "[]",
		ForecastOccupancy: "auto",
	}
}

func loadEnergyConfig(ctx context.Context, q *db.Queries, gateway string) (db.EnergyConfig, error) {
	cfg, err := q.EnergyConfig(ctx, gateway)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultEnergyConfig(gateway), nil
	}
	return cfg, err
}

func disabledEnergySnapshot(now int64, priceSource string) energySnapshot {
	return energySnapshot{
		Enabled:       false,
		PublicVisible: false,
		Demo:          false,
		Now:           now,
		Timezone:      "Europe/Helsinki",
		Area:          "FI",
		PriceSource:   priceSource,
		Prices:        []energyPriceSlot{},
	}
}

func gatewayPriceSource(c db.EnergyConfig, shared string) string {
	if c.FixedPriceC.Valid {
		return "fixed"
	}
	return shared
}

func (a *app) sharedPriceSource(ctx context.Context, area string) (string, error) {
	source, err := a.AreaPriceSource(ctx, area)
	if errors.Is(err, sql.ErrNoRows) {
		return "elering", nil
	}
	return source, err
}

type plannedStay struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

func staysFromConfig(c db.EnergyConfig) []plannedStay {
	stays := []plannedStay{}
	_ = json.Unmarshal([]byte(c.PlannedStays), &stays)
	return stays
}

type energyConfigJSON struct {
	StationID         *int64        `json:"station_id"`
	ManualTargets     bool          `json:"manual_targets"`
	PlannedStays      []plannedStay `json:"planned_stays"`
	Enabled           bool          `json:"enabled"`
	PublicVisible     bool          `json:"public_visible"`
	Area              string        `json:"area"`
	PriceSource       string        `json:"price_source"`
	ForecastSource    string        `json:"forecast_source"`
	Latitude          *float64      `json:"latitude"`
	Longitude         *float64      `json:"longitude"`
	VatPercent        float64       `json:"vat_percent"`
	MarginC           float64       `json:"margin_c"`
	TransferDayC      float64       `json:"transfer_day_c"`
	TransferNightC    *float64      `json:"transfer_night_c"`
	TaxC              float64       `json:"tax_c"`
	ComfortFloor      float64       `json:"comfort_floor"`
	FrostFloor        float64       `json:"frost_floor"`
	MaxHeatKW         *float64      `json:"max_heat_kw"`
	OccupiedTempC     float64       `json:"occupied_temp_c"`
	UnoccupiedTempC   float64       `json:"unoccupied_temp_c"`
	ForecastOccupancy string        `json:"forecast_occupancy"`
	FixedPriceC       *float64      `json:"fixed_price_c"`
	// Null picks sensors automatically. A missing field keeps the saved choice.
	OutdoorSensor optField[string]   `json:"outdoor_sensor"`
	IndoorSensors optField[[]string] `json:"indoor_sensors"`
}

func toEnergyConfigJSON(c db.EnergyConfig, priceSource string) energyConfigJSON {
	return energyConfigJSON{
		StationID:         nullIntPtr(c.StationID),
		ManualTargets:     c.ManualTargets,
		PlannedStays:      staysFromConfig(c),
		Enabled:           c.Enabled,
		PublicVisible:     c.PublicVisible,
		Area:              c.Area,
		PriceSource:       gatewayPriceSource(c, priceSource),
		FixedPriceC:       nullFloatPtr(c.FixedPriceC),
		ForecastSource:    c.ForecastSource,
		Latitude:          nullFloatPtr(c.Latitude),
		Longitude:         nullFloatPtr(c.Longitude),
		VatPercent:        c.VatPercent,
		MarginC:           c.MarginC,
		TransferDayC:      c.TransferDayC,
		TransferNightC:    nullFloatPtr(c.TransferNightC),
		TaxC:              c.TaxC,
		ComfortFloor:      c.ComfortFloor,
		FrostFloor:        c.FrostFloor,
		MaxHeatKW:         nullFloatPtr(c.MaxHeatKw),
		OccupiedTempC:     c.OccupiedTempC,
		UnoccupiedTempC:   c.UnoccupiedTempC,
		ForecastOccupancy: c.ForecastOccupancy,
		OutdoorSensor:     optField[string]{Set: true, Valid: c.OutdoorSensor.Valid, Value: c.OutdoorSensor.String},
		IndoorSensors:     optField[[]string]{Set: true, Valid: c.IndoorSensors.Valid, Value: manualIndoor(c)},
	}
}

func nullFloatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	x := v.Float64
	return &x
}

func nullIntPtr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func ptrNullFloat(p *float64) sql.NullFloat64 {
	if p == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *p, Valid: true}
}

func ptrNullInt(p *int64) sql.NullInt64 {
	if p == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *p, Valid: true}
}

func floatPtr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64     { return &v }

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// datedFinlandVAT returns the applicable Finnish standard VAT percentage for a UTC unix timestamp.
func datedFinlandVAT(ts int64) float64 {
	if ts >= finlandVAT255Start {
		return 25.5
	}
	return 24.0
}

// stripFinlandVAT converts a VAT-inclusive Finnish spot price (c/kWh) to VAT-free EUR/MWh.
// Negative spot prices carry 0% VAT.
func stripFinlandVAT(priceInclCKwh float64, ts int64) float64 {
	if priceInclCKwh > 0 {
		vat := datedFinlandVAT(ts)
		return (priceInclCKwh / (1 + vat/100.0)) * 10.0
	}
	return priceInclCKwh * 10.0
}

// spotInclVAT converts a VAT-free EUR/MWh price to VAT-inclusive c/kWh.
// Negative prices carry 0% VAT.
func spotInclVAT(eurMwh float64, vatPercent float64) float64 {
	spotC := eurMwh / 10.0
	if spotC > 0 {
		return spotC * (1.0 + vatPercent/100.0)
	}
	return spotC
}

// transferRate returns the applicable transfer fee (c/kWh incl. VAT) for ts in Europe/Helsinki.
// Day rate applies 07:00–22:00 local time; night rate applies 22:00–07:00 if configured.
func transferRate(ts int64, dayC float64, nightC sql.NullFloat64) float64 {
	if !nightC.Valid {
		return dayC
	}
	h := time.Unix(ts, 0).In(helsinkiLoc).Hour()
	if h >= 7 && h < 22 {
		return dayC
	}
	return nightC.Float64
}

type priceBreakdown struct {
	SpotInclC float64
	MarginC   float64
	TransferC float64
	TaxC      float64
	AllInC    float64
}

func fixedPriceBreakdown(fixedC float64) priceBreakdown {
	return priceBreakdown{SpotInclC: fixedC, AllInC: fixedC}
}

func computePriceBreakdown(ts int64, eurMwh float64, cfg db.EnergyConfig) priceBreakdown {
	if cfg.FixedPriceC.Valid {
		return fixedPriceBreakdown(cfg.FixedPriceC.Float64)
	}
	spot := spotInclVAT(eurMwh, cfg.VatPercent)
	tr := transferRate(ts, cfg.TransferDayC, cfg.TransferNightC)
	return priceBreakdown{
		SpotInclC: spot,
		MarginC:   cfg.MarginC,
		TransferC: tr,
		TaxC:      cfg.TaxC,
		AllInC:    spot + cfg.MarginC + tr + cfg.TaxC,
	}
}

func priceAt(cfg db.EnergyConfig, prices []db.SpotPrice, ts int64) (priceBreakdown, string, bool) {
	if cfg.FixedPriceC.Valid {
		return fixedPriceBreakdown(cfg.FixedPriceC.Float64), "fixed", true
	}
	p, ok := lookupSpotPrice(prices, ts)
	if !ok {
		return priceBreakdown{}, "", false
	}
	return computePriceBreakdown(ts, p.EurMwh, cfg), p.Source, true
}

func validateSpotPrice(p db.SpotPrice) error {
	if p.Area == "" {
		return errors.New("missing price area")
	}
	if !isFinite(p.EurMwh) {
		return errors.New("non-finite spot price")
	}
	if p.EurMwh < -500 || p.EurMwh > 5000 {
		return fmt.Errorf("spot price out of bounds: %.2f EUR/MWh", p.EurMwh)
	}
	if p.Start <= 0 || p.End <= p.Start {
		return errors.New("invalid spot price interval")
	}
	if p.Start%900 != 0 || p.End%900 != 0 {
		return errors.New("spot price not quarter-aligned")
	}
	dur := p.End - p.Start
	if dur != 900 && dur != 3600 {
		return fmt.Errorf("unexpected spot price duration: %ds", dur)
	}
	return nil
}

// parseEleringPrices parses Elering's /api/nps/price JSON response into validated VAT-free rows.
func parseEleringPrices(body []byte, area string, fetched int64) ([]db.SpotPrice, error) {
	var raw struct {
		Success *bool `json:"success"`
		Data    map[string][]struct {
			Timestamp int64   `json:"timestamp"`
			Price     float64 `json:"price"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("invalid Elering response")
	}
	if raw.Success != nil && !*raw.Success {
		return nil, errors.New("unsuccessful status from Elering")
	}
	key := strings.ToLower(area)
	items := raw.Data[key]
	if len(items) == 0 {
		items = raw.Data[strings.ToUpper(area)]
	}
	if len(items) == 0 {
		return nil, errors.New("no area prices in Elering response")
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Timestamp < items[j].Timestamp })
	dedup := items[:0]
	for _, it := range items {
		if len(dedup) > 0 && dedup[len(dedup)-1].Timestamp == it.Timestamp {
			dedup[len(dedup)-1] = it
			continue
		}
		dedup = append(dedup, it)
	}
	items = dedup

	// Infer default step from observed consecutive deltas (900s or 3600s).
	defaultStep := int64(900)
	var count900, count3600 int
	for i := 0; i+1 < len(items); i++ {
		switch items[i+1].Timestamp - items[i].Timestamp {
		case 900:
			count900++
		case 3600:
			count3600++
		}
	}
	if count3600 > count900 {
		defaultStep = 3600
	}

	out := make([]db.SpotPrice, 0, len(items))
	for i, it := range items {
		step := defaultStep
		if i+1 < len(items) {
			d := items[i+1].Timestamp - it.Timestamp
			if d == 900 || d == 3600 {
				step = d
			}
		} else if i > 0 {
			d := it.Timestamp - items[i-1].Timestamp
			if d == 900 || d == 3600 {
				step = d
			}
		}
		row := db.SpotPrice{
			Area:    strings.ToUpper(area),
			Start:   it.Timestamp,
			End:     it.Timestamp + step,
			EurMwh:  it.Price,
			Source:  "elering",
			Fetched: fetched,
		}
		if err := validateSpotPrice(row); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// parsePorssisahkoPrices parses porssisahko.net v2/latest-prices.json and strips Finnish VAT.
func parsePorssisahkoPrices(body []byte, area string, fetched int64) ([]db.SpotPrice, error) {
	var raw struct {
		Prices []struct {
			Price     float64 `json:"price"`
			StartDate string  `json:"startDate"`
			EndDate   string  `json:"endDate"`
		} `json:"prices"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("invalid porssisahko response")
	}
	if len(raw.Prices) == 0 {
		return nil, errors.New("porssisahko response has no prices")
	}
	out := make([]db.SpotPrice, 0, len(raw.Prices))
	for _, it := range raw.Prices {
		st, err := time.Parse(time.RFC3339Nano, it.StartDate)
		if err != nil {
			return nil, errors.New("invalid porssisahko startDate")
		}
		en, err := time.Parse(time.RFC3339Nano, it.EndDate)
		if err != nil {
			return nil, errors.New("invalid porssisahko endDate")
		}
		startSec := st.UTC().Unix()
		// porssisahko.net uses endDate ending in :59.999Z; round nearest second so 15-min slots align.
		endSec := (en.UTC().UnixMilli() + 500) / 1000
		if !isFinite(it.Price) {
			return nil, errors.New("non-finite porssisahko price")
		}
		row := db.SpotPrice{
			Area:    strings.ToUpper(area),
			Start:   startSec,
			End:     endSec,
			EurMwh:  stripFinlandVAT(it.Price, startSec),
			Source:  "porssisahko",
			Fetched: fetched,
		}
		if err := validateSpotPrice(row); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	dedup := out[:0]
	for _, row := range out {
		if len(dedup) > 0 && dedup[len(dedup)-1].Start == row.Start {
			dedup[len(dedup)-1] = row
			continue
		}
		dedup = append(dedup, row)
	}
	return dedup, nil
}

// parseFMIForecast parses FMI WFS BsWfsElement simple feature XML for Temperature and WindSpeedMS.
func parseFMIForecast(body []byte, now int64) ([]db.WeatherForecast, error) {
	type bsElement struct {
		Time  string `xml:"Time"`
		Name  string `xml:"ParameterName"`
		Value string `xml:"ParameterValue"`
	}
	type member struct {
		Element bsElement `xml:"BsWfsElement"`
	}
	type featureCollection struct {
		TimeStamp string   `xml:"timeStamp,attr"`
		Members   []member `xml:"member"`
	}
	var fc featureCollection
	if err := xml.Unmarshal(body, &fc); err != nil {
		return nil, errors.New("invalid FMI forecast XML")
	}
	issued := now
	if fc.TimeStamp != "" {
		if ts, err := time.Parse(time.RFC3339, fc.TimeStamp); err == nil {
			issued = ts.UTC().Unix()
		}
	}
	type slot struct {
		temp     float64
		hasTemp  bool
		wind     float64
		hasWind  bool
		unixTime int64
	}
	byTime := make(map[int64]*slot)
	for _, m := range fc.Members {
		if m.Element.Time == "" || m.Element.Name == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.Element.Time))
		if err != nil {
			continue
		}
		valStr := strings.TrimSpace(m.Element.Value)
		if valStr == "" || strings.EqualFold(valStr, "NaN") {
			continue
		}
		v, err := strconv.ParseFloat(valStr, 64)
		if err != nil || !isFinite(v) {
			continue
		}
		ts := t.UTC().Unix()
		s := byTime[ts]
		if s == nil {
			s = &slot{unixTime: ts}
			byTime[ts] = s
		}
		switch strings.ToLower(strings.TrimSpace(m.Element.Name)) {
		case "temperature":
			if v < -80 || v > 70 {
				return nil, errors.New("FMI temperature out of bounds")
			}
			s.temp = v
			s.hasTemp = true
		case "windspeedms":
			if v >= 0 && v <= 150 {
				s.wind = v
				s.hasWind = true
			}
		}
	}
	out := make([]db.WeatherForecast, 0, len(byTime))
	for _, s := range byTime {
		if !s.hasTemp {
			continue
		}
		out = append(out, db.WeatherForecast{
			Start:       s.unixTime,
			Temperature: s.temp,
			Wind:        sql.NullFloat64{Float64: s.wind, Valid: s.hasWind},
			Issued:      issued,
			Source:      "fmi",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	if len(out) == 0 {
		return nil, errors.New("FMI forecast contained no temperature values")
	}
	return out, nil
}

func (a *app) fetchLimited(ctx context.Context, targetURL, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ruuvi-dash/2")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := a.energyClient.Do(req)
	if err != nil {
		return nil, errors.New("upstream request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Never read or log upstream error bodies.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, energyMaxBodyBytes+1))
	if err != nil {
		return nil, errors.New("failed to read upstream response")
	}
	if len(body) > energyMaxBodyBytes {
		return nil, errors.New("upstream response exceeded 1 MiB limit")
	}
	return body, nil
}

func (a *app) fetchElering(ctx context.Context, start, end time.Time, area string) ([]db.SpotPrice, error) {
	base := strings.TrimRight(a.eleringURL, "/")
	q := url.Values{}
	q.Set("start", start.UTC().Format("2006-01-02T15:04:05.000Z"))
	q.Set("end", end.UTC().Format("2006-01-02T15:04:05.000Z"))
	body, err := a.fetchLimited(ctx, base+"/api/nps/price?"+q.Encode(), "application/json")
	if err != nil {
		return nil, err
	}
	return parseEleringPrices(body, area, a.now().Unix())
}

func (a *app) fetchPorssisahko(ctx context.Context, area string) ([]db.SpotPrice, error) {
	base := strings.TrimRight(a.porssisahkoURL, "/")
	body, err := a.fetchLimited(ctx, base+"/v2/latest-prices.json", "application/json")
	if err != nil {
		return nil, err
	}
	return parsePorssisahkoPrices(body, area, a.now().Unix())
}

func (a *app) fetchFMIForecast(ctx context.Context, lat, lon float64) ([]db.WeatherForecast, error) {
	start := a.now().UTC().Truncate(time.Hour)
	// Harmonie comes first and wins where both cover an hour; the edited
	// forecast fills its gaps and the days beyond it.
	byStart := map[int64]db.WeatherForecast{}
	var errs []error
	for _, src := range []struct {
		name, id string
		hours    int
	}{
		{"Harmonie", "fmi::forecast::harmonie::surface::point::simple", 60},
		{"edited forecast", "fmi::forecast::edited::weather::scandinavia::point::simple", 240},
	} {
		q := url.Values{"latlon": {fmt.Sprintf("%.5f,%.5f", lat, lon)}, "parameters": {"Temperature,WindSpeedMS"}, "timestep": {"60"}, "starttime": {start.Format(time.RFC3339)}, "endtime": {start.Add(time.Duration(src.hours) * time.Hour).Format(time.RFC3339)}}
		body, err := a.fmiRequest(ctx, src.id, q)
		var rows []db.WeatherForecast
		if err == nil {
			rows, err = parseFMIForecast(body, start.Unix())
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", src.name, err))
			continue
		}
		for _, r := range rows {
			if _, ok := byStart[r.Start]; !ok {
				byStart[r.Start] = r
			}
		}
	}
	if len(byStart) == 0 {
		return nil, errors.Join(errs...)
	}
	if len(errs) > 0 {
		log.Printf("energy FMI forecast partial: %v", errors.Join(errs...))
	}
	return slices.SortedFunc(maps.Values(byStart), func(x, y db.WeatherForecast) int { return cmp.Compare(x.Start, y.Start) }), nil
}

func (a *app) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *app) wakeEnergyPoller() {
	if a.energyWake == nil {
		return
	}
	select {
	case a.energyWake <- struct{}{}:
	default:
	}
}

func (s *store) ensureSeedModel(ctx context.Context, gateway string, now int64) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	if _, err := q.EnergyConfig(ctx, gateway); err != nil {
		return err
	}
	n, err := q.CountEnergyModels(ctx, gateway)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = q.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
		Gateway:  gateway,
		Created:  now,
		Kind:     "seed",
		BaseKw:   seedBaseKW,
		UaKwPerK: seedUAKWPerK,
		LagHours: 0,
		Active:   true,
	})
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) saveSpotPricesTx(ctx context.Context, rows []db.SpotPrice) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	for _, r := range rows {
		if err := q.UpsertSpotPrice(ctx, db.UpsertSpotPriceParams(r)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var errForecastMoved = errors.New("forecast location changed during fetch")

const maxForecastAge = 12 * 3600

// saveForecastTx stores a forecast only if the configuration still asks for it at the
// coordinates it was fetched for, so a slow fetch cannot overwrite a newer location.
func (s *store) saveForecastTx(ctx context.Context, fetchedFor db.EnergyConfig, rows []db.WeatherForecast) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	cfg, err := q.EnergyConfig(ctx, fetchedFor.Gateway)
	if errors.Is(err, sql.ErrNoRows) {
		return errForecastMoved
	}
	if err != nil {
		return err
	}
	if cfg.ForecastSource != "fmi" || cfg.Latitude != fetchedFor.Latitude || cfg.Longitude != fetchedFor.Longitude {
		return errForecastMoved
	}
	if err := q.ClearForecast(ctx, fetchedFor.Gateway); err != nil {
		return err
	}
	for _, r := range rows {
		r.Gateway = fetchedFor.Gateway
		if err := q.InsertForecast(ctx, db.InsertForecastParams(r)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// helsinkiDayBounds returns [start, end) UTC unix timestamps for the Helsinki calendar day containing t.
func helsinkiDayBounds(t time.Time) (int64, int64) {
	loc := t.In(helsinkiLoc)
	start := time.Date(loc.Year(), loc.Month(), loc.Day(), 0, 0, 0, 0, helsinkiLoc)
	end := time.Date(loc.Year(), loc.Month(), loc.Day()+1, 0, 0, 0, 0, helsinkiLoc)
	return start.Unix(), end.Unix()
}

func inHelsinkiReleaseWindow(t time.Time) bool {
	loc := t.In(helsinkiLoc)
	mins := loc.Hour()*60 + loc.Minute()
	return mins >= 13*60+45 && mins <= 16*60
}

func afterHelsinkiReleaseStart(t time.Time) bool {
	loc := t.In(helsinkiLoc)
	return loc.Hour()*60+loc.Minute() >= 13*60+45
}

// nextEnergyPollDelay computes the next sleep interval for the energy poller.
func nextEnergyPollDelay(now time.Time, coversTomorrow bool, failures int) time.Duration {
	if failures > 0 {
		shift := min(failures-1, 6)
		d := time.Minute << shift
		if d > time.Hour {
			return time.Hour
		}
		return d
	}
	if inHelsinkiReleaseWindow(now) && !coversTomorrow {
		return 10 * time.Minute
	}
	return 15 * time.Minute
}

func secondaryPriceSource(primary string) string {
	if primary == "porssisahko" {
		return "elering"
	}
	return "porssisahko"
}

// pollEnergyOnce checks whether spot prices or per-gateway forecasts need refreshing,
// commits atomically, notifies SSE clients only after commit, and returns the next poll delay.
func (a *app) pollEnergyOnce(ctx context.Context) time.Duration {
	if a.updatePicks(ctx) {
		a.notify()
	}
	now := a.now()
	configs, err := a.AllEnergyConfigs(ctx)
	if err != nil {
		log.Printf("energy poller configs: %v", err)
		return 15 * time.Minute
	}
	var enabled []db.EnergyConfig
	for _, cfg := range configs {
		if cfg.Enabled {
			enabled = append(enabled, cfg)
		}
	}
	if len(enabled) == 0 {
		return 15 * time.Minute
	}
	for _, cfg := range enabled {
		if err := a.ensureSeedModel(ctx, cfg.Gateway, now.Unix()); err != nil {
			log.Printf("energy seed model (%s): %v", cfg.Gateway, err)
		}
	}

	_, todayEnd := helsinkiDayBounds(now)
	_, tomorrowEnd := helsinkiDayBounds(time.Unix(todayEnd+3600, 0))

	// All sites in an area share one preferred source and one retry schedule.
	feeds, err := a.EnabledPriceFeeds(ctx)
	if err != nil {
		log.Printf("energy poller price feeds: %v", err)
		return 15 * time.Minute
	}
	failures := 0
	coversTomorrow := true
	for _, pref := range feeds {
		area, primary := pref.Area, pref.PriceSource
		a.energyMu.Lock()
		feed := a.energy.prices[area]
		a.energyMu.Unlock()
		if feed.primary != primary {
			feed = priceFeedState{primary: primary}
		}
		latestEnd, err := a.LatestSpotPriceEnd(ctx, area)
		if err != nil {
			log.Printf("energy poller latest price: %v", err)
			return 15 * time.Minute
		}
		coversHorizon := latestEnd >= now.Unix()+10*3600
		areaCoversTomorrow := latestEnd >= tomorrowEnd
		needPrices := !coversHorizon || (afterHelsinkiReleaseStart(now) && !areaCoversTomorrow)

		updated := false
		if needPrices {
			source := primary
			if feed.failures >= 3 && feed.failures%2 == 1 {
				source = secondaryPriceSource(primary)
			}
			var rows []db.SpotPrice
			if source == "porssisahko" {
				rows, err = a.fetchPorssisahko(ctx, area)
			} else {
				start := now.UTC().Add(-48 * time.Hour).Truncate(time.Hour)
				end := now.UTC().Add(48 * time.Hour).Truncate(time.Hour)
				rows, err = a.fetchElering(ctx, start, end, area)
			}
			if err != nil {
				feed.failures++
				feed.lastError = fmt.Sprintf("Spot price feed (%s) unavailable: %v", source, err)
				log.Printf("energy price fetch (%s): %v", source, err)
			} else if err := a.saveSpotPricesTx(ctx, rows); err != nil {
				log.Printf("energy price save: %v", err)
			} else {
				feed.failures = 0
				feed.lastError = ""
				if len(rows) > 0 {
					if end := rows[len(rows)-1].End; end > latestEnd {
						latestEnd = end
					}
					areaCoversTomorrow = latestEnd >= tomorrowEnd
					updated = true
				}
			}
		}
		failures = max(failures, feed.failures)
		a.energyMu.Lock()
		if a.energy.prices == nil {
			a.energy.prices = make(map[string]priceFeedState)
		}
		a.energy.prices[area] = feed
		a.energyMu.Unlock()
		if updated {
			a.notify()
		}
		if !areaCoversTomorrow {
			coversTomorrow = false
		}
	}

	// Optional FMI weather forecast and station observations per enabled gateway.
	newObservations := false
	for _, cfg := range enabled {
		if cfg.ForecastSource != "fmi" || !cfg.Latitude.Valid || !cfg.Longitude.Valid {
			a.energyMu.Lock()
			if st, ok := a.energy.byGateway[cfg.Gateway]; ok {
				st.lastForecastErr = ""
				st.observationError = ""
			}
			a.energyMu.Unlock()
			continue
		}
		issued, err := a.ForecastIssued(ctx, cfg.Gateway)
		if err != nil {
			log.Printf("energy forecast issued (%s): %v", cfg.Gateway, err)
		} else {
			a.energyMu.Lock()
			st := a.energy.gatewayState(cfg.Gateway)
			posChanged := !st.hasForecastPos ||
				st.lastForecastLat != cfg.Latitude.Float64 ||
				st.lastForecastLon != cfg.Longitude.Float64
			a.energyMu.Unlock()
			if issued == 0 || now.Unix()-issued >= 3*3600 || posChanged {
				rows, err := a.fetchFMIForecast(ctx, cfg.Latitude.Float64, cfg.Longitude.Float64)
				if err != nil {
					a.energyMu.Lock()
					a.energy.gatewayState(cfg.Gateway).lastForecastErr = fmt.Sprintf("Weather forecast unavailable: %v", err)
					a.energyMu.Unlock()
					log.Printf("energy FMI forecast (%s): %v", cfg.Gateway, err)
				} else if err := a.saveForecastTx(ctx, cfg, rows); err != nil {
					if !errors.Is(err, errForecastMoved) {
						log.Printf("energy forecast save (%s): %v", cfg.Gateway, err)
					}
				} else {
					a.energyMu.Lock()
					st := a.energy.gatewayState(cfg.Gateway)
					st.lastForecastErr = ""
					st.lastForecastLat = cfg.Latitude.Float64
					st.lastForecastLon = cfg.Longitude.Float64
					st.hasForecastPos = true
					a.energyMu.Unlock()
					a.notify()
				}
			}
		}
		obsCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		stored, obsErr := a.refreshObservations(obsCtx, cfg)
		cancel()
		newObservations = newObservations || stored
		a.energyMu.Lock()
		st := a.energy.gatewayState(cfg.Gateway)
		old := st.observationError
		st.observationError = ""
		if obsErr != nil {
			log.Printf("energy FMI observations (%s): %v", cfg.Gateway, obsErr)
			st.observationError = "FMI observations are incomplete. Check the station ID or retry by saving settings."
			if errors.Is(obsErr, errNoNearbyStation) {
				st.observationError = "No nearby FMI station reported temperatures. Enter an FMI station ID."
			}
		}
		changed := old != st.observationError
		a.energyMu.Unlock()
		if changed {
			a.notify()
		}
	}

	if newObservations && a.updatePicks(ctx) {
		a.notify()
	}

	return nextEnergyPollDelay(now, coversTomorrow, failures)
}

func (a *app) runEnergyPoller(ctx context.Context) {
	for {
		delay := a.pollEnergyOnce(ctx)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.energyWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// backfillEleringPrices fetches missing Elering spot prices in 30-day chunks covering [from, to].
func (a *app) backfillEleringPrices(ctx context.Context, area string, from, to int64) (int, error) {
	if from <= 0 || to <= from {
		return 0, nil
	}
	const chunkSec = 30 * 86400
	inserted := 0
	for cur := from; cur < to; cur += chunkSec {
		end := min(cur+chunkSec, to)
		existing, err := a.SpotPricesRange(ctx, db.SpotPricesRangeParams{
			Area:  area,
			End:   cur,
			Start: end,
		})
		if err != nil {
			return inserted, err
		}
		var covered int64
		for _, p := range existing {
			lo := max(p.Start, cur)
			hi := min(p.End, end)
			if hi > lo {
				covered += hi - lo
			}
		}
		// Skip chunk if already >= 98% covered by stored prices.
		if covered*100 >= (end-cur)*98 {
			continue
		}
		rows, err := a.fetchElering(ctx, time.Unix(cur, 0).UTC(), time.Unix(end, 0).UTC(), area)
		if err != nil {
			return inserted, err
		}
		if len(rows) > 0 {
			if err := a.saveSpotPricesTx(ctx, rows); err != nil {
				return inserted, err
			}
			inserted += len(rows)
		}
	}
	if inserted > 0 {
		a.notify()
	}
	return inserted, nil
}

// --- API response structs ---

type energyPriceSlot struct {
	Source     string   `json:"source"`
	Start      int64    `json:"start"`
	End        int64    `json:"end"`
	SpotInclC  float64  `json:"spotInclC"`
	MarginC    float64  `json:"marginC"`
	TransferC  float64  `json:"transferC"`
	TaxC       float64  `json:"taxC"`
	AllInC     float64  `json:"allInC"`
	Tier       string   `json:"tier"`
	EstKW      *float64 `json:"estKW"`
	EstCostEur *float64 `json:"estCostEur"`
	TempC      *float64 `json:"tempC"`
	TempSource string   `json:"tempSource"`
}

type energySnapshot struct {
	Outlook          *energyOutlook      `json:"outlook"`
	Tips             *energyTips         `json:"tips"`
	SpotOnly         bool                `json:"spotOnly"`
	Enabled          bool                `json:"enabled"`
	PublicVisible    bool                `json:"publicVisible"`
	Demo             bool                `json:"demo"`
	Now              int64               `json:"now"`
	Timezone         string              `json:"timezone"`
	Area             string              `json:"area"`
	PriceSource      string              `json:"priceSource"`
	ForecastSource   string              `json:"forecastSource"`
	PriceFeedError   string              `json:"priceFeedError"`
	ForecastError    string              `json:"forecastError"`
	PricesUpdatedAt  int64               `json:"pricesUpdatedAt"`
	ForecastIssuedAt int64               `json:"forecastIssuedAt"`
	Prices           []energyPriceSlot   `json:"prices"`
	Burn             *burnRate           `json:"burn"`
	Timing           *timingAdvice       `json:"timing"`
	Model            *energyModelSummary `json:"model"`
}

type priceFeedStats struct {
	Count   int64 `json:"count"`
	First   int64 `json:"first"`
	Last    int64 `json:"last"`
	Fetched int64 `json:"fetched"`
}

type meterImportRecord struct {
	ID       int64  `json:"id"`
	Filename string `json:"filename"`
	Imported int64  `json:"imported"`
	Rows     int64  `json:"rows"`
	First    int64  `json:"first"`
	Last     int64  `json:"last"`
}

type adminEnergyResponse struct {
	ResolvedStation  *int64               `json:"resolvedStation"`
	ObservationError string               `json:"observationError"`
	Config           energyConfigJSON     `json:"config"`
	Models           []energyModelSummary `json:"models"`
	Imports          []meterImportRecord  `json:"imports"`
	MeterStats       energyPeriodStats    `json:"meterStats"`
	PriceStats       priceFeedStats       `json:"priceStats"`
	ForecastIssued   int64                `json:"forecastIssued"`
	PriceFeedError   string               `json:"priceFeedError"`
	ForecastError    string               `json:"forecastError"`
	ActiveReport     *modelFitResult      `json:"activeReport"`
	Sensors          []energySensor       `json:"sensors"`
	SensorsChanged   bool                 `json:"sensorsChanged"` // since the active model was fitted
}

type energySensor struct {
	Mac    string `json:"mac"`
	Name   string `json:"name"`
	Hidden bool   `json:"hidden"`
	Pick   string `json:"pick"`
}

// energyHandler serves GET /api/energy from SQLite on every request (no durable in-memory state).
func (a *app) energyHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	now := a.now().Unix()
	isAdmin := a.session(r) != ""
	gw, err := a.resolveGateway(ctx, r, isAdmin)
	if err != nil {
		return err
	}
	if !gw.ok {
		shared, err := a.sharedPriceSource(ctx, "FI")
		if err != nil {
			return err
		}
		return respond(w, disabledEnergySnapshot(now, shared))
	}
	cfg, err := loadEnergyConfig(ctx, a.Queries, gw.mac)
	if err != nil {
		return err
	}
	if !cfg.Enabled || (!cfg.PublicVisible && !isAdmin) {
		if !isAdmin {
			shared, err := a.sharedPriceSource(ctx, cfg.Area)
			if err != nil {
				return err
			}
			return respond(w, disabledEnergySnapshot(now, shared))
		}
		shared, err := a.sharedPriceSource(ctx, cfg.Area)
		if err != nil {
			return err
		}
		return respond(w, energySnapshot{
			Enabled:       false,
			PublicVisible: cfg.PublicVisible,
			Demo:          false,
			Now:           now,
			Timezone:      "Europe/Helsinki",
			Area:          cfg.Area,
			PriceSource:   gatewayPriceSource(cfg, shared),
			Prices:        []energyPriceSlot{},
		})
	}
	if err := a.ensureSeedModel(ctx, gw.mac, now); err != nil {
		return err
	}
	snap, err := a.buildEnergySnapshot(ctx, cfg, now, isAdmin)
	if err != nil {
		return err
	}
	return respond(w, snap)
}

func (a *app) adminEnergyGetHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	gw, err := a.resolveGateway(ctx, r, true)
	if err != nil {
		return err
	}
	cfg, err := loadEnergyConfig(ctx, a.Queries, gw.mac)
	if err != nil {
		return err
	}
	if cfg.Enabled {
		if err := a.ensureSeedModel(ctx, gw.mac, a.now().Unix()); err != nil {
			return err
		}
	}
	dbModels, err := a.EnergyModels(ctx, gw.mac)
	if err != nil {
		return err
	}
	models := make([]energyModelSummary, len(dbModels))
	var activeModel *db.EnergyModel
	for i, m := range dbModels {
		models[i] = toEnergyModelSummary(m)
		if m.Active {
			copyM := m
			activeModel = &copyM
		}
	}
	dbImports, err := a.MeterImports(ctx, gw.mac)
	if err != nil {
		return err
	}
	imports := make([]meterImportRecord, len(dbImports))
	for i, imp := range dbImports {
		imports[i] = meterImportRecord{
			ID: imp.ID, Filename: imp.Filename, Imported: imp.Imported,
			Rows: imp.Rows, First: imp.FirstTs, Last: imp.LastTs,
		}
	}
	pStats, err := a.SpotPriceStats(ctx, cfg.Area)
	if err != nil {
		return err
	}
	fIssued, err := a.ForecastIssued(ctx, gw.mac)
	if err != nil {
		return err
	}
	meterStats, err := a.computePeriodStats(ctx, cfg)
	if err != nil {
		return err
	}

	chosen, all, err := loadSensorSet(ctx, a.Queries, gw.mac)
	if err != nil {
		return err
	}
	sensors := make([]energySensor, len(all))
	for i, s := range all {
		sensors[i] = energySensor{s.Mac, s.Name, s.Hidden, s.Pick}
	}

	var activeReport *modelFitResult
	if activeModel != nil && activeModel.Kind == "fit" {
		if rep, err := a.evaluateSavedModel(ctx, *activeModel, cfg); err == nil {
			activeReport = rep
		}
	}

	a.energyMu.Lock()
	priceErr := a.energy.prices[cfg.Area].lastError
	var forecastErr, obsErr string
	if st, ok := a.energy.byGateway[gw.mac]; ok {
		forecastErr = st.lastForecastErr
		obsErr = st.observationError
	}
	a.energyMu.Unlock()
	if cfg.FixedPriceC.Valid {
		priceErr = ""
	}
	if cfg.ForecastSource != "fmi" {
		forecastErr, obsErr = "", ""
	}

	priceSource, err := a.sharedPriceSource(ctx, cfg.Area)
	if err != nil {
		return err
	}
	return respond(w, adminEnergyResponse{
		ResolvedStation:  nullIntPtr(cfg.ResolvedStation),
		ObservationError: obsErr,
		Config:           toEnergyConfigJSON(cfg, priceSource),
		Models:           models,
		Imports:          imports,
		MeterStats:       meterStats,
		PriceStats:       priceFeedStats{Count: pStats.Count, First: pStats.FirstTs, Last: pStats.LastTs, Fetched: pStats.Fetched},
		ForecastIssued:   fIssued,
		PriceFeedError:   priceErr,
		ForecastError:    forecastErr,
		ActiveReport:     activeReport,
		Sensors:          sensors,
		SensorsChanged: activeModel != nil && activeModel.Kind == "fit" && activeModel.Sensors != "" &&
			activeModel.Sensors != chosen.visible(all).key(),
	})
}

func (a *app) adminEnergyPostHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	gw, err := a.resolveGateway(ctx, r, true)
	if err != nil {
		return err
	}
	body := energyConfigJSON{
		Area:              "FI",
		OccupiedTempC:     defaultOccupiedTempC,
		UnoccupiedTempC:   defaultUnoccupiedTempC,
		ForecastOccupancy: "auto",
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Area == "" {
		body.Area = "FI"
	}
	if body.Area != "FI" {
		return problem{400, "Unsupported bidding area"}
	}
	source := strings.TrimSpace(body.PriceSource)
	switch source {
	case "", "elering", "porssisahko", "fixed":
	default:
		return problem{400, "Invalid price source"}
	}
	if body.FixedPriceC != nil && (!isFinite(*body.FixedPriceC) || *body.FixedPriceC < 0 || *body.FixedPriceC > 1000) {
		return problem{400, "Fixed price must be between 0 and 1000 c/kWh"}
	}
	switch body.ForecastSource {
	case "", "fmi":
	default:
		return problem{400, "Invalid forecast source"}
	}
	if body.ForecastSource == "fmi" {
		if body.Latitude == nil || body.Longitude == nil ||
			!isFinite(*body.Latitude) || !isFinite(*body.Longitude) ||
			*body.Latitude < -90 || *body.Latitude > 90 ||
			*body.Longitude < -180 || *body.Longitude > 180 {
			return problem{400, "Valid latitude and longitude are required for FMI forecast"}
		}
	} else {
		if body.Latitude != nil && (!isFinite(*body.Latitude) || *body.Latitude < -90 || *body.Latitude > 90) {
			return problem{400, "Invalid latitude"}
		}
		if body.Longitude != nil && (!isFinite(*body.Longitude) || *body.Longitude < -180 || *body.Longitude > 180) {
			return problem{400, "Invalid longitude"}
		}
	}
	if !isFinite(body.VatPercent) || body.VatPercent < 0 || body.VatPercent > 50 {
		return problem{400, "VAT must be between 0 and 50%"}
	}
	if !isFinite(body.MarginC) || body.MarginC < 0 || body.MarginC > 500 ||
		!isFinite(body.TransferDayC) || body.TransferDayC < 0 || body.TransferDayC > 500 ||
		!isFinite(body.TaxC) || body.TaxC < 0 || body.TaxC > 500 {
		return problem{400, "Tariff components must be non-negative finite numbers"}
	}
	if body.TransferNightC != nil && (!isFinite(*body.TransferNightC) || *body.TransferNightC < 0 || *body.TransferNightC > 500) {
		return problem{400, "Night transfer rate must be a non-negative finite number"}
	}
	if !isFinite(body.ComfortFloor) || !isFinite(body.FrostFloor) || body.ComfortFloor < -20 || body.ComfortFloor > 40 || body.FrostFloor < -20 || body.FrostFloor > 40 {
		return problem{400, "Minimum temperatures must be between -20 and 40 °C"}
	}
	if body.FrostFloor > body.ComfortFloor {
		return problem{400, "Absolute minimum cannot be above the comfort minimum"}
	}
	if body.MaxHeatKW != nil && (!isFinite(*body.MaxHeatKW) || *body.MaxHeatKW <= 0 || *body.MaxHeatKW > 1000) {
		return problem{400, "Maximum heating power must be positive"}
	}
	if !body.ManualTargets {
		body.OccupiedTempC, body.UnoccupiedTempC = defaultOccupiedTempC, defaultUnoccupiedTempC
	}
	if !isFinite(body.OccupiedTempC) || !isFinite(body.UnoccupiedTempC) ||
		body.OccupiedTempC < -10 || body.OccupiedTempC > 40 ||
		body.UnoccupiedTempC < -10 || body.UnoccupiedTempC > 40 {
		return problem{400, "Occupancy target temperatures must be between -10 and 40 °C"}
	}
	if body.UnoccupiedTempC >= body.OccupiedTempC {
		return problem{400, "Unoccupied target temperature must be below occupied target temperature"}
	}
	if body.ForecastOccupancy == "" {
		body.ForecastOccupancy = "auto"
	}
	switch body.ForecastOccupancy {
	case "auto", "occupied", "unoccupied":
	default:
		return problem{400, "Invalid forecast occupancy mode"}
	}

	if body.StationID != nil && (*body.StationID <= 0 || *body.StationID > 2147483647) {
		return problem{400, "Invalid FMI station ID"}
	}
	if len(body.PlannedStays) > 365 {
		return problem{400, "Too many stays"}
	}
	if body.PlannedStays == nil {
		body.PlannedStays = []plannedStay{}
	}
	for _, stay := range body.PlannedStays {
		_, e1 := time.Parse(time.DateOnly, stay.Start)
		_, e2 := time.Parse(time.DateOnly, stay.End)
		if e1 != nil || e2 != nil || stay.End < stay.Start {
			return problem{400, "Check the start and end dates of each stay"}
		}
	}
	encoded, _ := json.Marshal(body.PlannedStays)
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	if err := gw.requireCurrent(ctx, q); err != nil {
		return err
	}
	if err := q.EnsureGatewayEnergyConfig(ctx, gw.mac); err != nil {
		return err
	}
	old, err := q.EnergyConfig(ctx, gw.mac)
	if err != nil {
		return err
	}
	fixed := old.FixedPriceC
	feedSource := ""
	switch source {
	case "fixed":
		if body.FixedPriceC != nil {
			fixed = sql.NullFloat64{Float64: *body.FixedPriceC, Valid: true}
		} else if !old.FixedPriceC.Valid {
			return problem{400, "Enter a fixed price"}
		}
	case "elering", "porssisahko":
		fixed = sql.NullFloat64{}
		feedSource = source
	case "":
		if body.FixedPriceC != nil {
			if !old.FixedPriceC.Valid {
				return problem{400, "Choose fixed price as the price source first"}
			}
			fixed = sql.NullFloat64{Float64: *body.FixedPriceC, Valid: true}
		}
	}
	outdoorSensor, indoorSensors, err := manualSensors(ctx, q, gw.mac, body, old)
	if err != nil {
		return err
	}
	resolved := ptrNullInt(body.StationID)
	moved := old.Latitude != ptrNullFloat(body.Latitude) || old.Longitude != ptrNullFloat(body.Longitude)
	if moved {
		if err := q.ClearForecast(ctx, gw.mac); err != nil {
			return err
		}
	} else if body.StationID == nil && !old.StationID.Valid {
		resolved = old.ResolvedStation
	}
	if err := q.SaveEnergyConfig(ctx, db.SaveEnergyConfigParams{
		OutdoorSensor:     outdoorSensor,
		IndoorSensors:     indoorSensors,
		StationID:         ptrNullInt(body.StationID),
		ResolvedStation:   resolved,
		ManualTargets:     body.ManualTargets,
		PlannedStays:      string(encoded),
		Enabled:           body.Enabled,
		PublicVisible:     body.PublicVisible,
		Area:              body.Area,
		FixedPriceC:       fixed,
		ForecastSource:    body.ForecastSource,
		Latitude:          ptrNullFloat(body.Latitude),
		Longitude:         ptrNullFloat(body.Longitude),
		VatPercent:        body.VatPercent,
		MarginC:           body.MarginC,
		TransferDayC:      body.TransferDayC,
		TransferNightC:    ptrNullFloat(body.TransferNightC),
		TaxC:              body.TaxC,
		ComfortFloor:      body.ComfortFloor,
		FrostFloor:        body.FrostFloor,
		MaxHeatKw:         ptrNullFloat(body.MaxHeatKW),
		OccupiedTempC:     body.OccupiedTempC,
		UnoccupiedTempC:   body.UnoccupiedTempC,
		ForecastOccupancy: body.ForecastOccupancy,
		Gateway:           gw.mac,
	}); err != nil {
		return err
	}
	// Every spot site shares the feed, so a form that leaves it out must not revert it.
	var feedChanged int64
	if feedSource != "" {
		feedChanged, err = q.SetAreaPriceSource(ctx, db.SetAreaPriceSourceParams{Area: body.Area, PriceSource: feedSource})
		if err != nil {
			return err
		}
	}
	if body.Enabled {
		n, err := q.CountEnergyModels(ctx, gw.mac)
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := q.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
				Gateway:  gw.mac,
				Created:  a.now().Unix(),
				Kind:     "seed",
				BaseKw:   seedBaseKW,
				UaKwPerK: seedUAKWPerK,
				LagHours: 0,
				Active:   true,
			}); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.updatePicks(ctx)
	if body.Enabled && moved {
		a.energyMu.Lock()
		a.energy.gatewayState(gw.mac).hasForecastPos = false
		a.energyMu.Unlock()
	}
	if body.Enabled || feedChanged > 0 {
		a.wakeEnergyPoller()
	}
	a.notify()
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) adminEnergyActivateHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	gw, err := a.resolveGateway(ctx, r, true)
	if err != nil {
		return err
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.ID <= 0 {
		return problem{400, "Invalid model ID"}
	}
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	if err := gw.requireCurrent(ctx, q); err != nil {
		return err
	}
	if _, err := q.GetEnergyModel(ctx, db.GetEnergyModelParams{Gateway: gw.mac, ID: body.ID}); errors.Is(err, sql.ErrNoRows) {
		return problem{404, "Model not found"}
	} else if err != nil {
		return err
	}
	if err := q.DeactivateEnergyModels(ctx, gw.mac); err != nil {
		return err
	}
	n, err := q.ActivateEnergyModel(ctx, db.ActivateEnergyModelParams{Gateway: gw.mac, ID: body.ID})
	if err != nil {
		return err
	}
	if n != 1 {
		return problem{404, "Model not found"}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.notify()
	return respond(w, map[string]bool{"ok": true})
}
