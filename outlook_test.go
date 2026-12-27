// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

func TestStationDiscoveryBackfillAndFallback(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	c, csrf := signIn(t, a)
	now := time.Now().UTC().Truncate(time.Hour)
	a.nowFn = func() time.Time { return now }
	cfg, err := a.EnergyConfig(ctx, "")
	check(t, err)
	body := toEnergyConfigJSON(cfg, "elering")
	body.Enabled = true
	body.ForecastSource = "fmi"
	body.Latitude, body.Longitude = floatPtr(0), floatPtr(0)
	save := func(code int) {
		b, e := json.Marshal(body)
		check(t, e)
		call(t, a, "POST", "/api/admin/energy", string(b), code, c, csrf)
	}
	body.PlannedStays = []plannedStay{{"2024-01-02", "2024-01-01"}}
	save(400)
	body.PlannedStays = nil
	save(200)
	cfg, err = a.EnergyConfig(ctx, "")
	check(t, err)
	first := now.Unix() - 65*86400
	_, err = a.InsertMeterImport(ctx, db.InsertMeterImportParams{Sha256: []byte{1}, First: first, Last: first + 31*86400})
	check(t, err)
	queries := 0
	gap := first + 10*3600
	var outageFrom, outageTo int64
	station := func(id int, pos, value string) string {
		return fmt.Sprintf(`<member><PointTimeSeriesObservation><featureOfInterest><SF_SpatialSamplingFeature><sampledFeature><LocationCollection><member><Location><identifier>%d</identifier></Location></member></LocationCollection></sampledFeature><shape><Point><pos>%s</pos></Point></shape></SF_SpatialSamplingFeature></featureOfInterest><result><MeasurementTimeseries><point><MeasurementTVP><value>%s</value></MeasurementTVP></point></MeasurementTimeseries></result></PointTimeSeriesObservation></member>`, id, pos, value)
	}
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		queries++
		q := r.URL.Query()
		if strings.HasSuffix(q.Get("storedquery_id"), "timevaluepair") {
			if q.Get("bbox") == "" {
				t.Fatal("missing discovery bounds")
			}
			return makeHTTPResponse(200, "<collection>"+station(1, "0 0", "NaN")+station(2, "0.2 0", "1")+station(3, "0.1 0", "2")+"</collection>"), nil
		}
		if q.Get("fmisid") != "3" || q.Get("parameters") != "TA_PT1H_AVG" {
			t.Fatal("wrong station or parameter")
		}
		from, e := time.Parse(time.RFC3339, q.Get("starttime"))
		check(t, e)
		to, e := time.Parse(time.RFC3339, q.Get("endtime"))
		check(t, e)
		if to.Sub(from) >= 30*24*time.Hour {
			t.Fatal("oversized request")
		}
		var b strings.Builder
		b.WriteString("<collection>")
		for ts := from; !ts.After(to); ts = ts.Add(time.Hour) {
			if ts.Unix() == gap+3600 || ts.Unix() > outageFrom && ts.Unix() <= outageTo {
				continue
			}
			fmt.Fprintf(&b, "<member><BsWfsElement><Time>%s</Time><ParameterName>TA_PT1H_AVG</ParameterName><ParameterValue>3.5</ParameterValue></BsWfsElement></member>", ts.Format(time.RFC3339))
		}
		b.WriteString("</collection>")
		return makeHTTPResponse(200, b.String()), nil
	})}
	for _, want := range []bool{true, false} {
		stored, err := a.refreshObservations(ctx, cfg)
		check(t, err)
		if stored != want {
			t.Fatalf("stored new observations: %t, want %t", stored, want)
		}
		cfg, err = a.EnergyConfig(ctx, "")
		check(t, err)
	}
	obs, err := a.stationTemperatures(ctx, cfg, first, now.Unix())
	check(t, err)
	if queries != 4 || obs[first] == nil || obs[gap] != nil || len(obs) != 31*24+47 || obs[now.Unix()-3600] == nil {
		t.Fatalf("expected end-stamped, idempotent backfill, %d queries %d rows", queries, len(obs))
	}

	older := first - 40*86400
	outageFrom, outageTo = older, older+10*86400
	_, err = a.InsertMeterImport(ctx, db.InsertMeterImportParams{Sha256: []byte{2}, First: older, Last: older + 20*86400})
	check(t, err)
	before := queries
	for range 2 {
		if _, err := a.refreshObservations(ctx, cfg); !errors.Is(err, errStationGaps) {
			t.Fatalf("a station outage must be reported: %v", err)
		}
	}
	if queries != before+1 {
		t.Fatalf("a settled month with an outage must be fetched once, got %d fetches", queries-before)
	}
	// A second, fully empty settled month should also be attempted just once.
	empty := older - 30*86400
	outageFrom, outageTo = empty, older
	_, err = a.InsertMeterImport(ctx, db.InsertMeterImportParams{Sha256: []byte{3}, First: empty, Last: older})
	check(t, err)
	before = queries
	for range 2 {
		if _, err := a.refreshObservations(ctx, cfg); !errors.Is(err, errStationGaps) {
			t.Fatalf("missing observations must still warn: %v", err)
		}
	}
	if queries != before+1 {
		t.Fatalf("empty month fetched %d times", queries-before)
	}
	for _, role := range []string{"indoor", "outdoor"} {
		check(t, a.Register(ctx, role))
		_, err = a.Exec("UPDATE sensors SET pick=? WHERE mac=?", role, role)
		check(t, err)
	}
	_, err = a.Exec("INSERT INTO readings(mac,measured,received,temperature,humidity,pressure,provisional) VALUES(?,?,?,18,50,100,0)", "indoor", now.Unix(), now.Unix())
	check(t, err)
	snap, err := a.buildEnergySnapshot(ctx, cfg, now.Unix(), true)
	check(t, err)
	if snap.Burn.OutdoorTemp == nil || *snap.Burn.OutdoorTemp != 3.5 {
		t.Fatal("missing live observation fallback")
	}
	body.StationID = int64Ptr(9)
	save(200)
	cfg, err = a.EnergyConfig(ctx, "")
	check(t, err)
	obs, err = a.stationTemperatures(ctx, cfg, first, now.Unix())
	check(t, err)
	if len(obs) != 0 || cfg.ResolvedStation.Int64 != 9 {
		t.Fatal("station override reused unrelated history")
	}
}

func TestNewStationObservationsResolvePicksInSamePoll(t *testing.T) {
	a := isolated(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Hour)
	a.nowFn = func() time.Time { return now }
	post(t, a, sample(now.Unix()-60, -4), 200)
	for h := int64(1); h <= 9*24; h++ {
		at := now.Unix() - h*3600
		_, err := a.Exec("INSERT INTO readings(mac,measured,received,temperature,humidity,pressure) VALUES('AA',?,?,-4,80,101)", at, at)
		check(t, err)
	}
	expect := func(want string) {
		t.Helper()
		sn, err := a.GetSensor(ctx, "AA")
		check(t, err)
		if sn.Pick != want {
			t.Fatalf("got pick %q, want %q", sn.Pick, want)
		}
	}

	c, csrf := signIn(t, a)
	call(t, a, "POST", "/api/admin/energy", `{"enabled":true,"area":"FI","forecast_source":"fmi","latitude":60,"longitude":25,"station_id":100,"comfort_floor":10,"frost_floor":5}`, 200, c, csrf)
	gw, err := a.GatewayByMac(ctx, "GW")
	check(t, err)
	if cached := a.pickChecks[gw.ID]; cached.at != now.Unix() || cached.station.Int64 != 100 {
		t.Fatalf("saving did not cache a check for the station: %+v", cached)
	}
	expect(pickUndecided)

	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if q.Get("fmisid") != "100" {
			return makeHTTPResponse(503, ""), nil
		}
		from, err := time.Parse(time.RFC3339, q.Get("starttime"))
		check(t, err)
		to, err := time.Parse(time.RFC3339, q.Get("endtime"))
		check(t, err)
		var b strings.Builder
		b.WriteString("<collection>")
		for ts := from; !ts.After(to); ts = ts.Add(time.Hour) {
			fmt.Fprintf(&b, "<member><BsWfsElement><Time>%s</Time><ParameterName>TA_PT1H_AVG</ParameterName><ParameterValue>-4</ParameterValue></BsWfsElement></member>", ts.Format(time.RFC3339))
		}
		b.WriteString("</collection>")
		return makeHTTPResponse(200, b.String()), nil
	})}
	a.pollEnergyOnce(ctx)
	expect(pickOutdoor)
}

func TestForecastMergeAndFailure(t *testing.T) {
	a := isolated(t)
	now := time.Now().UTC().Truncate(time.Hour)
	a.nowFn = func() time.Time { return now }
	fail := ""
	a.energyClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		src := q.Get("storedquery_id")
		if fail != "" && strings.Contains(src, fail) {
			return makeHTTPResponse(503, "upstream detail"), nil
		}
		temp := 1
		if strings.Contains(src, "edited") {
			temp = 2
		}
		var body strings.Builder
		body.WriteString("<collection>")
		times := []string{q.Get("starttime"), q.Get("endtime")}
		if temp == 2 {
			times = append(times, now.Add(time.Hour).Format(time.RFC3339))
		}
		for _, ts := range times {
			fmt.Fprintf(&body, "<member><BsWfsElement><Time>%s</Time><ParameterName>Temperature</ParameterName><ParameterValue>%d</ParameterValue></BsWfsElement></member>", ts, temp)
		}
		body.WriteString("</collection>")
		return makeHTTPResponse(200, body.String()), nil
	})}
	rows, err := a.fetchFMIForecast(t.Context(), 0, 0)
	check(t, err)
	if len(rows) != 4 || rows[0].Temperature != 1 || rows[1].Start != now.Add(time.Hour).Unix() || rows[1].Temperature != 2 || rows[3].Start != now.Add(240*time.Hour).Unix() {
		t.Fatalf("expected Harmonie first, with the edited forecast filling its gaps and the later days: %+v", rows)
	}
	for _, fail = range []string{"harmonie", "edited"} {
		rows, err = a.fetchFMIForecast(t.Context(), 0, 0)
		check(t, err)
		if len(rows) != map[string]int{"harmonie": 3, "edited": 2}[fail] {
			t.Fatal("single forecast fallback failed")
		}
	}
}

func TestForecastTargetsAndTrainingIsolation(t *testing.T) {
	var hours []hourlyJoin
	for d := range 40 {
		tin := 12.0
		if d%2 != 0 {
			tin = 18
		}
		if d >= 30 {
			tin = 28
		}
		for h := range 24 {
			out := 1.0
			if d >= 30 {
				out = 12
			}
			hours = append(hours, hourlyJoin{HourStart: int64(d*24+h) * 3600, Tout: out, Station: floatPtr(0), Tin: tin, KWh: 1})
		}
	}
	days, _ := aggregateDailySamples(hours, 14)
	var indices []int
	for i := range 30 {
		indices = append(indices, i)
	}
	f := prepareFold(hours, days, fitOptions{UnoccupiedTempC: 14, OccupiedTempC: 20}, indices)
	if f.opts.UnoccupiedTempC != 12 || f.opts.OccupiedTempC != 18 || f.offsets[0] != 1 {
		t.Fatal("test period affected targets or offsets")
	}
	m := thermalModel{UAKWPerK: 0.1, CapacityKWhPerK: floatPtr(12)}
	lag := computeLagMap(hours, 0)
	pred := forecastDays(m, lag, days, f.opts)
	if pred[30] != 0 || pred[1] <= pred[0] {
		t.Fatal("only cold days should infer stays")
	}
	days[1].DeltaTin = 5
	days[1].MeanTin = 21
	days[1].Hours[0].Tin = 22
	if forecastDays(m, lag, days, f.opts)[1] != pred[1] {
		t.Fatal("forecast used measured temperature or rise")
	}
	if predictDailyWithLag(m, lag, days, f.opts)[1] == pred[1] {
		t.Fatal("explaining should account for indoor rise")
	}
}

func TestOutlookStaysDSTAndPricing(t *testing.T) {
	today := time.Date(2024, 3, 30, 0, 0, 0, 0, helsinkiLoc)
	cfg := db.EnergyConfig{UnoccupiedTempC: 12, OccupiedTempC: 18, PlannedStays: `[{"start":"2024-03-31","end":"2024-04-01"}]`}
	m := thermalModel{UAKWPerK: 1, DailyBandPct: floatPtr(0), WeeklyBandPct: floatPtr(12)}
	b := &burnRate{OutdoorTemp: floatPtr(0), TodayKWh: floatPtr(7), TodayEur: floatPtr(3)}
	station := map[int64]*float64{}
	for d := today.AddDate(-1, 0, -40); d.Before(today.AddDate(-1, 3, 0)); d = d.Add(time.Hour) {
		station[d.Unix()] = floatPtr(1)
	}
	var fc []db.WeatherForecast
	for ts := today.Unix(); ts < today.AddDate(0, 0, 6).Unix(); ts += 3600 {
		fc = append(fc, db.WeatherForecast{Start: ts})
	}
	o := buildOutlook(cfg, m, b, nil, fc, today, 0, 0, floatPtr(10), "test", station)
	kwh := func(i int) float64 { return *o.Days[i].KWh }
	if len(o.Days) != 7 || kwh(0) != 7 || kwh(1) != 23*18 || kwh(2) != 24*18 || kwh(3) != 24*12 || math.Abs(*o.Days[1].Euro-23*18*0.1) > 1e-9 || !o.Days[2].Estimated {
		t.Fatal("incorrect local stay, DST or price")
	}
	if o.Days[6].KWh != nil || o.Days[6].Euro != nil || o.WeekKWh != nil || o.WeekEuro != nil {
		t.Fatal("a day without a weather forecast must stay empty")
	}
	if !(*o.Days[5].High-kwh(5) > *o.Days[1].High-kwh(1)) || *o.Days[1].Low >= kwh(1) || *o.Days[1].EuroHigh <= *o.Days[1].Euro {
		t.Fatal("ranges must widen with lead time")
	}
	share := math.Hypot(0.12, winterSpread)
	if o.Month == nil || o.Month.Years != 1 || o.Season == nil || math.Abs(o.Season.High-o.Season.KWh*(1+share)) > 1e-6 || math.Abs(o.Season.Low-o.Season.KWh*(1-share)) > 1e-6 {
		t.Fatal("normal-weather projection missing or its range is wrong")
	}
	full := append(fc, db.WeatherForecast{Start: today.AddDate(0, 0, 7).Unix()})
	for ts := today.AddDate(0, 0, 6).Unix(); ts < today.AddDate(0, 0, 7).Unix(); ts += 3600 {
		full = append(full, db.WeatherForecast{Start: ts})
	}
	sort.Slice(full, func(i, j int) bool { return full[i].Start < full[j].Start })
	o = buildOutlook(cfg, m, b, nil, full, today, 0, 0, floatPtr(10), "test", station)
	if o.WeekKWh == nil || o.WeekEuro == nil || math.Abs(*o.WeekEuro-3-(*o.WeekKWh-7)*0.1) > 1e-8 || *o.WeekHigh <= *o.WeekKWh {
		t.Fatal("complete week needs a total, cost and range")
	}
	var meters []db.MeterReading
	for h := range 14 * 24 {
		ts := today.Unix() - int64(14*24-h)*3600
		use, price := 1., 5.
		if h/24%2 == 1 {
			use, price = 2, 10
		}
		if h%24 >= 12 {
			use *= 2
			price += 2
		}
		meters = append(meters, db.MeterReading{Start: ts, End: ts + 3600, Kwh: use, SpotC: sql.NullFloat64{Float64: price, Valid: true}})
	}
	cfg.MarginC = 1
	tips, recent := timingHistory(cfg, meters, nil, today)
	var energy float64
	for _, r := range meters {
		energy += r.Kwh
	}
	timingEuro := 1. / 3 * energy / 100 * 365 / 14
	if tips.Days != 14 || tips.YearPrice != nil || math.Abs(tips.TimingEuro-timingEuro) > 1e-7 || recent == nil || math.Abs(tips.SaunaEuro-.04) > 1e-8 || math.Abs(tips.PreheatEuro-.2) > 1e-8 {
		t.Fatalf("wrong price split: %+v", tips)
	}
	if short, _ := timingHistory(cfg, meters[:13*24], nil, today); short.Days != 0 || short.SaunaEuro != 0 {
		t.Fatalf("under two weeks of days must give no tips: %+v", short)
	}
}

func TestForecastBandsScaleWithLoad(t *testing.T) {
	var days []dailySample
	var actual, pred []float64
	for i := range 20 {
		p := 10.0
		if i%2 == 0 {
			p = 50
		}
		days = append(days, dailySample{Day: int64(i) * 86400})
		pred = append(pred, p)
		actual = append(actual, p*1.2)
	}
	daily, weekly := forecastBands(days, actual, pred)
	if daily == nil || weekly == nil || math.Abs(*daily-20) > 1e-9 || math.Abs(*weekly-20) > 1e-9 {
		t.Fatalf("bands should be 20%% of the forecast, got %v %v", daily, weekly)
	}
}

func TestOutlookRestartsLagAfterGapAndOrdersNegativeCosts(t *testing.T) {
	today := time.Date(2026, 1, 5, 0, 0, 0, 0, helsinkiLoc)
	cfg := db.EnergyConfig{UnoccupiedTempC: 15, OccupiedTempC: 20, ForecastOccupancy: "unoccupied", PlannedStays: "[]"}
	m := thermalModel{UAKWPerK: 0.1, LagHours: 12, DailyBandPct: floatPtr(10), WeeklyBandPct: floatPtr(5)}
	var fc []db.WeatherForecast
	var prices []db.SpotPrice
	for ts := today.AddDate(0, 0, 1).Unix(); ts < today.AddDate(0, 0, 7).Unix(); ts += 900 {
		prices = append(prices, db.SpotPrice{Start: ts, End: ts + 900, EurMwh: -50})
		if ts >= today.AddDate(0, 0, 2).Unix() && ts < today.AddDate(0, 0, 3).Unix() {
			continue
		}
		temp := 0.0
		if ts < today.AddDate(0, 0, 2).Unix() {
			temp = -25
		}
		fc = append(fc, db.WeatherForecast{Start: ts, Temperature: temp})
	}
	burn := &burnRate{TodayKWh: floatPtr(30), TodayEur: floatPtr(3), Measured: true}
	o := buildOutlook(cfg, m, burn, prices, fc, today, -25, 0, nil, "", nil)
	if o.Days[0].Low != nil || !o.Days[0].Measured {
		t.Fatalf("a metered day needs no range: %+v", o.Days[0])
	}
	if o.Days[2].KWh != nil || math.Abs(*o.Days[3].KWh-24*0.1*15) > 1e-9 {
		t.Fatalf("lag carried across the gap: day 3 %.3f kWh", *o.Days[3].KWh)
	}
	if d := o.Days[3]; *d.Euro >= 0 || *d.EuroLow > *d.EuroHigh {
		t.Fatalf("negative-price bounds out of order: %+v", d)
	}
	m.DailyBandPct = nil
	if buildOutlook(cfg, m, burn, prices, fc, today, -25, 0, nil, "", nil) != nil {
		t.Fatal("an uncalibrated model must not give ranges")
	}
}

func TestHourlyMeterReadingPricedOverItsQuarters(t *testing.T) {
	cfg := db.EnergyConfig{VatPercent: 0}
	var prices []db.SpotPrice
	for i, eur := range []float64{0, 0, 0, 400} {
		st := int64(i) * 900
		prices = append(prices, db.SpotPrice{Start: st, End: st + 900, EurMwh: eur})
	}
	var kwh, cost float64
	for _, q := range meterQuarters(db.MeterReading{Start: 0, End: 3600, Kwh: 4}, prices, cfg) {
		kwh += q.kwh
		cost += q.kwh * q.allC
	}
	if kwh != 4 || cost/kwh != 10 {
		t.Fatalf("hourly reading priced at %.2f c/kWh, want 10", cost/kwh)
	}
	if c, ok := intervalAllInC(prices, 0, 3600, cfg); !ok || c != 10 {
		t.Fatalf("hour priced at %.2f c/kWh, want 10", c)
	}
	if _, ok := intervalAllInC(prices[:3], 0, 3600, cfg); ok {
		t.Fatal("an hour with an unpriced quarter must stay unpriced")
	}
}

func TestObservationSaveCountsOnlyChangedValues(t *testing.T) {
	a := isolated(t)
	for _, c := range []struct {
		temp float64
		want int64
	}{{1.5, 1}, {1.5, 0}, {2.0, 1}} {
		n, err := a.SaveObservation(t.Context(), db.SaveObservationParams{Station: 1, Start: 3600, Temperature: c.temp})
		check(t, err)
		if n != c.want {
			t.Fatalf("saving %.1f °C reported %d changed rows, want %d", c.temp, n, c.want)
		}
	}
}

func TestOutlookTotalsSixDaysWhileTodayWaits(t *testing.T) {
	today := time.Date(2026, 1, 5, 0, 0, 0, 0, helsinkiLoc)
	cfg := db.EnergyConfig{UnoccupiedTempC: 15, OccupiedTempC: 20, ForecastOccupancy: "unoccupied", PlannedStays: "[]"}
	m := thermalModel{UAKWPerK: 0.1, DailyBandPct: floatPtr(10), WeeklyBandPct: floatPtr(5)}
	var fc []db.WeatherForecast
	for ts := today.AddDate(0, 0, 1).Unix(); ts <= today.AddDate(0, 0, 7).Unix(); ts += 3600 {
		fc = append(fc, db.WeatherForecast{Start: ts})
	}
	o := buildOutlook(cfg, m, &burnRate{}, nil, fc, today, 0, 0, nil, "", nil)
	if o.WeekDays != 6 || o.WeekKWh == nil || math.Abs(*o.WeekKWh-6*24*0.1*15) > 1e-9 {
		t.Fatalf("expected a six-day total: %+v", o)
	}
	band := func(measured bool) float64 {
		o := buildOutlook(cfg, m, &burnRate{TodayKWh: floatPtr(500), Measured: measured}, nil, fc, today, 0, 0, nil, "", nil)
		return *o.WeekHigh - *o.WeekLow
	}
	if band(true) >= band(false) {
		t.Fatal("a metered day must not widen the week's model-error band")
	}
	o = buildOutlook(cfg, m, &burnRate{TodayKWh: floatPtr(1)}, nil, fc[:100], today, 0, 0, nil, "", nil)
	if o.WeekDays != 0 || o.WeekKWh != nil {
		t.Fatal("a missing forecast day must leave the week total empty")
	}
}

func TestCappedForecastBuysTheShortfallBack(t *testing.T) {
	m := thermalModel{UAKWPerK: 1}
	capKW := 10.0
	var debt, total float64
	for _, out := range []float64{-10, 15, 15, 15, 15} {
		kw, heat := m.predictCapped(powerInput{Tin: 20, ToutLag: out, MaxHeatKW: &capKW}, &debt, 1)
		if heat > capKW {
			t.Fatalf("heat %.1f kW exceeds the cap", heat)
		}
		total += kw
	}
	if total != 30+4*5 || debt != 0 {
		t.Fatalf("got %.1f kWh with %.1f kWh still owed, want all 50 kWh delivered", total, debt)
	}
}

func TestHeaterCapAppliesToEvaluationAndTraining(t *testing.T) {
	capKW := 2.0
	var hours []hourlyJoin
	for h := range 24 {
		hours = append(hours, hourlyJoin{HourStart: int64(h) * 3600, Tout: -30, Tin: 20, KWh: 2})
	}
	days, _ := aggregateDailySamples(hours, 15)
	m := thermalModel{UAKWPerK: 0.2}
	pred := predictDailyWithLag(m, computeLagMap(hours, 0), days, fitOptions{UnoccupiedTempC: 15, OccupiedTempC: 20, MaxHeatKW: &capKW})
	if math.Abs(pred[0]-24*capKW) > 1e-9 {
		t.Fatalf("evaluation predicted %.1f kWh past a %.0f kW cap", pred[0], capKW)
	}
	if !reachedCap(days[0], &capKW, 0) || reachedCap(days[0], nil, 0) {
		t.Fatal("a day at the cap must be left out of training only when a cap is set")
	}
	if reachedCap(days[0], &capKW, 0.5) {
		t.Fatal("household base load counted as heating at the cap")
	}
}

func TestOutlookCarriesHeatOwedUnderTheCapAndClearsItAcrossGaps(t *testing.T) {
	today := time.Date(2026, 1, 5, 0, 0, 0, 0, helsinkiLoc)
	cfg := db.EnergyConfig{UnoccupiedTempC: 15, OccupiedTempC: 20, ForecastOccupancy: "unoccupied", PlannedStays: "[]", MaxHeatKw: sql.NullFloat64{Float64: 10, Valid: true}}
	m := thermalModel{UAKWPerK: 0.1, DailyBandPct: floatPtr(0), WeeklyBandPct: floatPtr(0)}
	var fc []db.WeatherForecast
	for ts := today.AddDate(0, 0, 1).Unix(); ts < today.AddDate(0, 0, 7).Unix(); ts += 900 {
		if ts >= today.AddDate(0, 0, 2).Unix() && ts < today.AddDate(0, 0, 2).Unix()+6*3600 {
			continue
		}
		fc = append(fc, db.WeatherForecast{Start: ts, Temperature: 5})
	}
	base := 24 * 0.1 * 10
	o := buildOutlook(cfg, m, &burnRate{}, nil, fc, today, 5, 1000, nil, "", nil)
	if math.Abs(*o.Days[1].KWh-24*10) > 1e-9 {
		t.Fatalf("today's unpaid heat must keep the heaters at the cap tomorrow: %.2f kWh", *o.Days[1].KWh)
	}
	if o.Days[2].KWh != nil || math.Abs(*o.Days[3].KWh-base) > 1e-9 {
		t.Fatalf("heat owed before a gap was charged after it: %.2f kWh", *o.Days[3].KWh)
	}
	if got := heldIndoorC(20, 6, floatPtr(12)); got != 19.5 {
		t.Fatalf("6 kWh owed on 12 kWh/K holds %.2f °C, want 19.5", got)
	}
}
