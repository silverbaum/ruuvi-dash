// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

type thermalModel struct {
	ForecastDaily  *float64
	ForecastWeekly *float64
	DailyBandPct   *float64
	WeeklyBandPct  *float64
	LearnedLow     *float64
	LearnedHigh    *float64

	ID                 int64
	Created            int64
	Kind               string
	FittedFrom         *int64
	FittedTo           *int64
	BaseKW             float64
	UAKWPerK           float64
	KneeC              *float64
	UAColdKWPerK       *float64
	CapacityKWhPerK    *float64
	LagHours           float64
	SolarGainKWPerKWM2 float64
	OccKW              float64
	ResidualSDKWhDay   *float64
	R2                 *float64
	CVRMSE             *float64
	WeeklyCVRMSE       *float64
	Days               *int64
	Active             bool
}

type energyModelSummary struct {
	ForecastDaily  *float64 `json:"forecastDaily"`
	ForecastWeekly *float64 `json:"forecastWeekly"`
	DailyBandPct   *float64 `json:"dailyBandPct"`
	WeeklyBandPct  *float64 `json:"weeklyBandPct"`
	LearnedLow     *float64 `json:"learnedLow"`
	LearnedHigh    *float64 `json:"learnedHigh"`

	ID                 int64    `json:"id"`
	Created            int64    `json:"created"`
	Kind               string   `json:"kind"`
	FittedFrom         *int64   `json:"fittedFrom"`
	FittedTo           *int64   `json:"fittedTo"`
	BaseKW             float64  `json:"baseKW"`
	UAKWPerK           float64  `json:"uaKWPerK"`
	KneeC              *float64 `json:"kneeC"`
	UAColdKWPerK       *float64 `json:"uaColdKWPerK"`
	CapacityKWhPerK    *float64 `json:"capacityKWhPerK"`
	TauHours           *float64 `json:"tauHours"`
	LagHours           float64  `json:"lagHours"`
	SolarGainKWPerKWM2 float64  `json:"solarGainKWPerKWM2"`
	OccKW              float64  `json:"occKW"`
	ResidualSDKWhDay   *float64 `json:"residualSDKWhDay"`
	R2                 *float64 `json:"r2"`
	CVRMSE             *float64 `json:"cvRMSE"`
	WeeklyCVRMSE       *float64 `json:"weeklyCVRMSE"`
	Days               *int64   `json:"days"`
	Active             bool     `json:"active"`
}

func fromDBModel(m db.EnergyModel) thermalModel {
	return thermalModel{
		ID:             m.ID,
		ForecastDaily:  nullFloatPtr(m.ForecastDaily),
		ForecastWeekly: nullFloatPtr(m.ForecastWeekly),
		DailyBandPct:   nullFloatPtr(m.DailyBandPct),
		WeeklyBandPct:  nullFloatPtr(m.WeeklyBandPct),
		LearnedLow:     nullFloatPtr(m.LearnedLow),
		LearnedHigh:    nullFloatPtr(m.LearnedHigh),

		Created:            m.Created,
		Kind:               m.Kind,
		FittedFrom:         nullIntPtr(m.FittedFrom),
		FittedTo:           nullIntPtr(m.FittedTo),
		BaseKW:             m.BaseKw,
		UAKWPerK:           m.UaKwPerK,
		KneeC:              nullFloatPtr(m.KneeC),
		UAColdKWPerK:       nullFloatPtr(m.UaColdKwPerK),
		CapacityKWhPerK:    nullFloatPtr(m.CapacityKwhPerK),
		LagHours:           m.LagHours,
		SolarGainKWPerKWM2: m.SolarGainKwPerKwm2,
		OccKW:              m.OccKw,
		ResidualSDKWhDay:   nullFloatPtr(m.ResidualSdKwhDay),
		R2:                 nullFloatPtr(m.R2),
		CVRMSE:             nullFloatPtr(m.CvRmse),
		WeeklyCVRMSE:       nullFloatPtr(m.WeeklyCvRmse),
		Days:               nullIntPtr(m.Days),
		Active:             m.Active,
	}
}

func toEnergyModelSummary(m db.EnergyModel) energyModelSummary {
	tm := fromDBModel(m)
	return tm.summary()
}

func (m thermalModel) tauHours() *float64 {
	if m.CapacityKWhPerK == nil || *m.CapacityKWhPerK <= 0 || m.UAKWPerK <= 0 {
		return nil
	}
	t := *m.CapacityKWhPerK / m.UAKWPerK
	return &t
}

func (m thermalModel) summary() energyModelSummary {
	return energyModelSummary{
		ID:             m.ID,
		ForecastDaily:  m.ForecastDaily,
		ForecastWeekly: m.ForecastWeekly,
		DailyBandPct:   m.DailyBandPct,
		WeeklyBandPct:  m.WeeklyBandPct,
		LearnedLow:     m.LearnedLow,
		LearnedHigh:    m.LearnedHigh,

		Created:            m.Created,
		Kind:               m.Kind,
		FittedFrom:         m.FittedFrom,
		FittedTo:           m.FittedTo,
		BaseKW:             m.BaseKW,
		UAKWPerK:           m.UAKWPerK,
		KneeC:              m.KneeC,
		UAColdKWPerK:       m.UAColdKWPerK,
		CapacityKWhPerK:    m.CapacityKWhPerK,
		TauHours:           m.tauHours(),
		LagHours:           m.LagHours,
		SolarGainKWPerKWM2: m.SolarGainKWPerKWM2,
		OccKW:              m.OccKW,
		ResidualSDKWhDay:   m.ResidualSDKWhDay,
		R2:                 m.R2,
		CVRMSE:             m.CVRMSE,
		WeeklyCVRMSE:       m.WeeklyCVRMSE,
		Days:               m.Days,
		Active:             m.Active,
	}
}

func normalizeSetpoints(unoccupiedC, occupiedC float64) (float64, float64) {
	if !isFinite(unoccupiedC) || !isFinite(occupiedC) || unoccupiedC >= occupiedC {
		return defaultUnoccupiedTempC, defaultOccupiedTempC
	}
	return unoccupiedC, occupiedC
}

// solarMeanIrradianceKWM2 returns daily-average extraterrestrial solar irradiance (kW/m^2)
// from UTC day-of-year and site latitude only. Returns 0 when latitude is unset.
func solarMeanIrradianceKWM2(ts int64, latDeg *float64) float64 {
	if latDeg == nil || !isFinite(*latDeg) {
		return 0
	}
	doy := float64(time.Unix(ts, 0).UTC().YearDay())
	phi := (*latDeg) * math.Pi / 180.0
	dr := 1.0 + 0.033*math.Cos(2.0*math.Pi*doy/365.0)
	delta := 0.409 * math.Sin(2.0*math.Pi*doy/365.0-1.39)
	x := max(-1.0, min(1.0, -math.Tan(phi)*math.Tan(delta)))
	ws := math.Acos(x)
	h0 := (24.0 / math.Pi) * 1.361 * dr * (ws*math.Sin(phi)*math.Sin(delta) + math.Cos(phi)*math.Cos(delta)*math.Sin(ws))
	if h0 <= 0 || !isFinite(h0) {
		return 0
	}
	return h0 / 24.0
}

// occupancyFromIndoor returns 1 during cold weather
// when the indoor temperature is at or above the midpoint between unoccupied and occupied targets.
func occupancyFromIndoor(tIn, tOut, unoccupiedC, occupiedC float64) float64 {
	unocc, occ := normalizeSetpoints(unoccupiedC, occupiedC)
	if tOut < 5 && tIn >= 0.5*(unocc+occ) {
		return 1.0
	}
	return 0.0
}

// resolveForecastOccupancy takes today's indoor temperature from the sensor when it is
// fresh, but occupancy from the setting or a planned stay when either states it. Only
// in auto mode outside a stay does a cold-day reading decide occupancy.
func resolveForecastOccupancy(cfg db.EnergyConfig, hasIndoor bool, tin, tout float64, day time.Time) (float64, float64, string, string) {
	target, occ := targetForDate(cfg, staysFromConfig(cfg), day)
	source := "default"
	if cfg.ForecastOccupancy != "auto" || occ == 1 {
		source = "manual"
	}
	if hasIndoor {
		target = tin
		if source == "default" && tout < 5 {
			occ = occupancyFromIndoor(tin, tout, cfg.UnoccupiedTempC, cfg.OccupiedTempC)
			source = "sensor"
		}
	}
	if occ == 1 {
		return target, occ, "occupied", source
	}
	return target, occ, "unoccupied", source
}

// predictCapped plans ahead under the heater cap. Heat the heaters cannot
// deliver is carried in debt and bought once demand falls below the cap, as
// the building cools while short and catches up afterwards. The smaller loss
// while it is cooler is ignored, so the estimate leans slightly high.
func (m thermalModel) predictCapped(in powerInput, debt *float64, hours float64) (totalKW, heatKW float64) {
	capKW := in.MaxHeatKW
	in.MaxHeatKW = nil
	totalKW, heatKW = m.predictPower(in)
	if capKW == nil || *capKW <= 0 {
		return totalKW, heatKW
	}
	want := heatKW + *debt/hours
	got := min(want, *capKW)
	*debt = (want - got) * hours
	return totalKW - heatKW + got, got
}

type powerInput struct {
	Timestamp int64
	Tin       float64
	ToutLag   float64
	DTinDt    float64
	Latitude  *float64
	Occupied  float64
	MaxHeatKW *float64
}

// predictPower computes total electric power and shiftable heating power under the 1R1C model
// with optional cold knee, latitude-only solar gain, and occupancy load.
func (m thermalModel) predictPower(in powerInput) (totalKW, heatKW float64) {
	var uaLoss float64
	if in.Tin > in.ToutLag {
		uaLoss = m.UAKWPerK * (in.Tin - in.ToutLag)
		if m.KneeC != nil && m.UAColdKWPerK != nil && in.ToutLag < *m.KneeC {
			extra := *m.UAColdKWPerK - m.UAKWPerK
			if extra > 0 {
				coldSpan := min(*m.KneeC, in.Tin) - in.ToutLag
				if coldSpan > 0 {
					uaLoss += extra * coldSpan
				}
			}
		}
	}
	var solarOffset float64
	if m.SolarGainKWPerKWM2 > 0 && in.Latitude != nil {
		solarOffset = m.SolarGainKWPerKWM2 * solarMeanIrradianceKWM2(in.Timestamp, in.Latitude)
	}
	var capTerm float64
	if m.CapacityKWhPerK != nil && *m.CapacityKWhPerK > 0 {
		capTerm = *m.CapacityKWhPerK * in.DTinDt
	}
	heatKW = max(0.0, uaLoss-solarOffset+capTerm)
	if in.MaxHeatKW != nil && *in.MaxHeatKW > 0 && heatKW > *in.MaxHeatKW {
		heatKW = *in.MaxHeatKW
	}
	occ := max(0.0, min(1.0, in.Occupied))
	totalKW = max(0.0, m.BaseKW) + max(0.0, m.OccKW)*occ + heatKW
	return totalKW, heatKW
}

// ewmaStep advances an exponential moving average with time constant lagHours over dtHours.
func ewmaStep(prev, current, dtHours, lagHours float64) float64 {
	if lagHours <= 0 || dtHours <= 0 {
		return current
	}
	alpha := 1.0 - math.Exp(-dtHours/lagHours)
	return alpha*current + (1.0-alpha)*prev
}

type burnComparison struct {
	WeatherFactor float64 `json:"weatherFactor"`
	PriceFactor   float64 `json:"priceFactor"`
	TotalFactor   float64 `json:"totalFactor"`
	TypicalKWh    float64 `json:"typicalKWh"`
	TypicalPriceC float64 `json:"typicalPriceC"`
	TrailingDays  int     `json:"trailingDays"`
}

type burnRate struct {
	Status           string          `json:"status"`
	Message          string          `json:"message"`
	Measured         bool            `json:"measured"`
	Uncalibrated     bool            `json:"uncalibrated"`
	ForecastMode     string          `json:"forecastMode"`
	UsesHiddenSensor bool            `json:"usesHiddenSensor"`
	NowKW            *float64        `json:"nowKW"`
	NowEurPerHour    *float64        `json:"nowEurPerHour"`
	PriceNowC        *float64        `json:"priceNowC"`
	TodayKWh         *float64        `json:"todayKWh"`
	TodayEur         *float64        `json:"todayEur"`
	PricedQuarters   int             `json:"pricedQuarters"`
	TotalQuarters    int             `json:"totalQuarters"`
	OutdoorTemp      *float64        `json:"outdoorTemp"`
	OutdoorName      string          `json:"outdoorName"`
	OutdoorAge       *int64          `json:"outdoorAge"`
	IndoorTemp       *float64        `json:"indoorTemp"`
	IndoorCount      int             `json:"indoorCount"`
	OccupancyMode    string          `json:"occupancyMode"`
	OccupancySource  string          `json:"occupancySource"`
	Comparison       *burnComparison `json:"comparison"`
}

type energyPeriodStats struct {
	Count          int64    `json:"count"`
	Hours          float64  `json:"hours"`
	First          int64    `json:"first"`
	Last           int64    `json:"last"`
	TotalKWh       float64  `json:"totalKWh"`
	KWhPerHDD      *float64 `json:"kwhPerHDD"`
	HDDBaseC       *float64 `json:"hddBaseC"`
	WeightedSpotC  *float64 `json:"weightedSpotC"`
	MarketAvgSpotC *float64 `json:"marketAvgSpotC"`
	CaptureRatio   *float64 `json:"captureRatio"`
}

type modelDailyPoint struct {
	Day          int64   `json:"day"`
	Date         string  `json:"date"`
	ActualKWh    float64 `json:"actualKWh"`
	PredictedKWh float64 `json:"predictedKWh"`
	ResidualKWh  float64 `json:"residualKWh"`
	ZScore       float64 `json:"zScore"`
	Flagged      bool    `json:"flagged"`
	MeanTout     float64 `json:"meanTout"`
	MeanTin      float64 `json:"meanTin"`
	Holdout      bool    `json:"holdout"`
}

type tauCheck struct {
	Episodes          int      `json:"episodes"`
	EmpiricalTauHours *float64 `json:"empiricalTauHours"`
	ModelTauHours     *float64 `json:"modelTauHours"`
	DisagreementPct   *float64 `json:"disagreementPct"`
	Warning           string   `json:"warning"`
}

type modelFitResult struct {
	offsets                 stationOffsets
	validationDays          []dailySample
	explaining, forecasting []float64
	OK                      bool                `json:"ok"`
	Insufficient            bool                `json:"insufficient"`
	Message                 string              `json:"message"`
	Candidate               *energyModelSummary `json:"candidate"`
	HoldoutR2               *float64            `json:"holdoutR2"`
	HoldoutRMSE             *float64            `json:"holdoutRMSE"`
	FullCVRMSE              *float64            `json:"fullCVRMSE"`
	FullWeeklyCVRMSE        *float64            `json:"fullWeeklyCVRMSE"`
	DailyPoints             []modelDailyPoint   `json:"dailyPoints"`
	TauCheck                *tauCheck           `json:"tauCheck"`
	PeriodStats             *energyPeriodStats  `json:"periodStats"`
}

func lookupSpotPrice(prices []db.SpotPrice, ts int64) (db.SpotPrice, bool) {
	// Binary search for the last price with Start <= ts.
	i := sort.Search(len(prices), func(i int) bool { return prices[i].Start > ts }) - 1
	if i >= 0 && prices[i].Start <= ts && ts < prices[i].End {
		return prices[i], true
	}
	return db.SpotPrice{}, false
}

func interpolateForecast(fc []db.WeatherForecast, ts int64) (float64, bool) {
	if len(fc) == 0 {
		return 0, false
	}
	idx := sort.Search(len(fc), func(i int) bool { return fc[i].Start >= ts })
	if idx < len(fc) && fc[idx].Start == ts {
		return fc[idx].Temperature, true
	}
	if idx > 0 && idx < len(fc) {
		a, b := fc[idx-1], fc[idx]
		if b.Start-a.Start <= 6*3600 {
			frac := float64(ts-a.Start) / float64(b.Start-a.Start)
			return a.Temperature + frac*(b.Temperature-a.Temperature), true
		}
	}
	if idx == 0 && fc[0].Start-ts <= 3600 {
		return fc[0].Temperature, true
	}
	if idx == len(fc) && ts-fc[len(fc)-1].Start <= 3600 {
		return fc[len(fc)-1].Temperature, true
	}
	return 0, false
}

// roleTempBuckets returns aligned bucketed mean temperatures for the given sensor MACs.
// Within each bucket, each sensor is averaged first and then sensors are averaged equally.
func (s *store) roleTempBuckets(ctx context.Context, macs []string, start, end, bucketSec int64) (map[int64]float64, error) {
	result := make(map[int64]float64)
	if len(macs) == 0 || end <= start || bucketSec <= 0 {
		return result, nil
	}
	placeholders := strings.Repeat("?,", len(macs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(macs)+3)
	args = append(args, bucketSec, bucketSec)
	for _, m := range macs {
		args = append(args, m)
	}
	args = append(args, start, end)
	query := `SELECT (measured / ?) * ? AS b, mac, AVG(temperature)
		FROM readings
		WHERE mac IN (` + placeholders + `) AND measured >= ? AND measured < ?
		GROUP BY b, mac
		ORDER BY b`
	rows, err := s.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sums := make(map[int64]float64)
	counts := make(map[int64]int)
	for rows.Next() {
		var b int64
		var mac string
		var avg float64
		if err := rows.Scan(&b, &mac, &avg); err != nil {
			return nil, err
		}
		sums[b] += avg
		counts[b]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for b, sum := range sums {
		result[b] = sum / float64(counts[b])
	}
	return result, nil
}

func sensorDisplayName(s sensor) string {
	if strings.TrimSpace(s.Name) != "" {
		return strings.TrimSpace(s.Name)
	}
	return s.Mac
}

func (a *app) buildEnergySnapshot(ctx context.Context, cfg db.EnergyConfig, now int64, isAdmin bool) (energySnapshot, error) {
	settingsCfg, err := a.Settings(ctx)
	if err != nil {
		return energySnapshot{}, err
	}
	activeDB, err := a.ActiveEnergyModel(ctx, cfg.Gateway)
	if errors.Is(err, sql.ErrNoRows) {
		if err := a.ensureSeedModel(ctx, cfg.Gateway, now); err != nil {
			return energySnapshot{}, err
		}
		activeDB, err = a.ActiveEnergyModel(ctx, cfg.Gateway)
	}
	if err != nil {
		return energySnapshot{}, err
	}
	model := fromDBModel(activeDB)
	summary := model.summary()
	modelSum := &summary
	cfg = effectiveTargets(cfg, model)
	if !isAdmin {
		modelSum.LearnedHigh, modelSum.LearnedLow = nil, nil
		cfg.PlannedStays, cfg.ForecastOccupancy = "[]", "auto"
	}

	// Load sensors belonging to this gateway respecting the hidden-sensor invariant.
	allSensors, err := a.list(ctx, true)
	if err != nil {
		return energySnapshot{}, err
	}
	chosen, _, err := loadSensorSet(ctx, a.Queries, cfg.Gateway)
	if err != nil {
		return energySnapshot{}, err
	}
	var outdoor *sensor
	var indoor []sensor
	usesHidden := false
	hiddenRole := false
	for i := range allSensors {
		sn := allSensors[i]
		if sn.gatewayMac != cfg.Gateway {
			continue
		}
		if !isAdmin && sn.Hidden {
			hiddenRole = hiddenRole || chosen.role(sn.Mac) != ""
			continue
		}
		switch chosen.role(sn.Mac) {
		case pickOutdoor:
			outdoor = &sn
			if sn.Hidden {
				usesHidden = true
			}
		case pickIndoor:
			indoor = append(indoor, sn)
			if sn.Hidden {
				usesHidden = true
			}
		}
	}

	// Fetch prices covering trailing year + today + horizon (up to now + 48h).
	todayStart, todayEnd := helsinkiDayBounds(time.Unix(now, 0))
	today := time.Unix(todayStart, 0).In(helsinkiLoc)
	station, err := a.stationTemperatures(ctx, cfg, 0, now/3600*3600)
	if err != nil {
		return energySnapshot{}, err
	}
	offsets := modelOffsets(activeDB, cfg)
	for ts, v := range station {
		*v += offsets[localHour(ts)]
	}

	horizonEnd := now + 48*3600
	var allPrices []db.SpotPrice
	if !cfg.FixedPriceC.Valid {
		allPrices, err = a.SpotPricesRange(ctx, db.SpotPricesRangeParams{
			Area:  cfg.Area,
			End:   today.AddDate(-1, 0, 0).Unix(),
			Start: horizonEnd,
		})
		if err != nil {
			return energySnapshot{}, err
		}
	}
	var pricesUpdatedAt int64
	for _, p := range allPrices {
		if p.Fetched > pricesUpdatedAt {
			pricesUpdatedAt = p.Fetched
		}
	}

	forecastRows, err := a.ForecastRange(ctx, db.ForecastRangeParams{
		Gateway: cfg.Gateway,
		Start:   todayStart,
		Start_2: now + 8*86400,
	})
	if err != nil {
		return energySnapshot{}, err
	}
	var forecastIssuedAt int64
	for _, f := range forecastRows {
		if f.Issued > forecastIssuedAt {
			forecastIssuedAt = f.Issued
		}
	}

	a.energyMu.Lock()
	priceErr := a.energy.prices[cfg.Area].lastError
	gwState := a.energy.gatewayState(cfg.Gateway)
	forecastErr := gwState.lastForecastErr
	obsErr := gwState.observationError
	a.energyMu.Unlock()
	if cfg.FixedPriceC.Valid {
		priceErr = ""
	}
	switch {
	case cfg.ForecastSource != "fmi":
		forecastRows, forecastErr = nil, ""
	case len(forecastRows) > 0 && now-forecastIssuedAt > maxForecastAge:
		forecastRows = nil
		forecastErr = strings.TrimSpace(forecastErr + " The weather forecast is more than 12 hours old, so it is not used.")
	}
	if cfg.ForecastSource == "fmi" && obsErr != "" {
		forecastErr = strings.TrimSpace(forecastErr + " " + obsErr)
	}

	// Compute current price now (even if sensors are unconfigured or stale).
	var priceNowC *float64
	if bd, _, ok := priceAt(cfg, allPrices, now); ok {
		priceNowC = floatPtr(bd.AllInC)
	}

	// Evaluate sensor readiness and freshness.
	burn := &burnRate{
		Uncalibrated:     model.Kind == "seed" || model.ResidualSDKWhDay == nil,
		ForecastMode:     "persistence",
		UsesHiddenSensor: usesHidden,
		PriceNowC:        priceNowC,
		TotalQuarters:    int((todayEnd - todayStart) / 900),
	}

	var outdoorTempNow float64
	var indoorTempNow float64
	var indoorMACs []string
	var outdoorMACs []string
	sensorsReady := false

	if outdoor != nil {
		burn.OutdoorName = sensorDisplayName(*outdoor)
		outdoorMACs = []string{outdoor.Mac}
		if outdoor.Latest != nil && now-outdoor.Latest.Time <= settingsCfg.Stale {
			outdoorTempNow = outdoor.Latest.Temperature
			burn.OutdoorAge = int64Ptr(max(0, now-outdoor.Latest.Time))
		}
	}
	if burn.OutdoorAge == nil && !hiddenRole {
		for ts := now/3600*3600 - 3600; ts >= now-3*3600; ts -= 3600 {
			if v := station[ts]; v != nil {
				outdoorTempNow = *v
				burn.OutdoorAge = int64Ptr(now - ts - 3600)
				burn.OutdoorName = "FMI station"
				break
			}
		}
	}
	for _, sn := range indoor {
		indoorMACs = append(indoorMACs, sn.Mac)
		if sn.Latest != nil && now-sn.Latest.Time <= settingsCfg.Stale {
			indoorTempNow += sn.Latest.Temperature
			burn.IndoorCount++
		}
	}
	switch {
	case hiddenRole || (outdoor == nil && burn.OutdoorAge == nil) || len(indoor) == 0:
		burn.Status = "configure_sensors"
		burn.Message = "Configure visible outdoor and indoor sensors"
		if isAdmin {
			burn.Message = "Choose the outdoor and indoor sensors under Settings → Energy"
		}
	case burn.OutdoorAge == nil:
		burn.Status = "stale_outdoor"
		burn.Message = "Outdoor sensor stale, no estimate"
	case burn.IndoorCount == 0:
		burn.Status = "stale_indoor"
		burn.Message = "Indoor sensor stale, no estimate"
	default:
		indoorTempNow /= float64(burn.IndoorCount)
		burn.OutdoorTemp = floatPtr(outdoorTempNow)
		burn.IndoorTemp = floatPtr(indoorTempNow)
		sensorsReady = true
		burn.Status = "ready"
	}
	var outlook *energyOutlook
	var tips *energyTips
	if hiddenRole {
		model = thermalModel{}
		modelSum = nil
	}
	var tOutLagNow float64
	latPtr := nullFloatPtr(cfg.Latitude)
	unoccC, occC := normalizeSetpoints(cfg.UnoccupiedTempC, cfg.OccupiedTempC)
	tInForecast, occForecast, occMode, occSource := resolveForecastOccupancy(cfg, sensorsReady, indoorTempNow, outdoorTempNow, today)
	if sensorsReady {
		burn.OccupancyMode = occMode
		burn.OccupancySource = occSource
	}

	var expected *float64
	var basis string
	if !hiddenRole {
		history, recent, err := a.energyHistory(ctx, cfg, model, allPrices, today, outdoorMACs, indoorMACs, station)
		if err != nil {
			return energySnapshot{}, err
		}
		if !isAdmin {
			history.YearPrice, history.AwayKWh, history.HomeKWh = nil, nil, nil
		}
		tips = &history
		expected, basis = expectedPrice(cfg, burn, allPrices, recent, today)
	}
	if sensorsReady {
		warmupStart := todayStart - int64(max(24.0, 4.0*model.LagHours))*3600
		outQ, err := a.roleTempBuckets(ctx, outdoorMACs, warmupStart, now+900, 900)
		if err != nil {
			return energySnapshot{}, err
		}
		inQ, err := a.roleTempBuckets(ctx, indoorMACs, todayStart-3600, now+900, 900)
		if err != nil {
			return energySnapshot{}, err
		}

		for q := warmupStart; q < now; q += 900 {
			if _, ok := outQ[q]; !ok && station[q/3600*3600] != nil {
				outQ[q] = *station[q/3600*3600]
			}
		}
		// Warm up EWMA outdoor lag up to todayStart.
		curOut := outdoorTempNow
		for q := warmupStart; q < todayStart; q += 900 {
			if v, ok := outQ[q]; ok {
				curOut = v
				break
			}
		}
		lagOut := curOut
		for q := warmupStart; q < todayStart; q += 900 {
			if v, ok := outQ[q]; ok {
				curOut = v
			}
			lagOut = ewmaStep(lagOut, curOut, 0.25, model.LagHours)
		}

		// Check if meter_readings fully covers today (after the fact).
		meterToday, err := a.MeterReadingsRange(ctx, db.MeterReadingsRangeParams{
			Gateway: cfg.Gateway,
			Start:   todayStart,
			Start_2: todayEnd,
		})
		if err != nil {
			return energySnapshot{}, err
		}
		var meterCovered int64
		var meterKWh, meterEur float64
		meterPriced := 0
		var meterMissing float64
		for _, mr := range meterToday {
			for _, q := range meterQuarters(mr, allPrices, cfg) {
				if q.start < todayStart || q.start >= todayEnd {
					continue
				}
				meterCovered += 900
				meterKWh += q.kwh
				if q.priced {
					meterEur += q.kwh * q.allC / 100
					meterPriced++
				} else {
					meterMissing += q.kwh
				}
			}
		}

		// Step across today's quarter-hours (92, 96, or 100 quarters on Helsinki DST days).
		currentQuarter := (now / 900) * 900
		lastIn := indoorTempNow
		hasPrevIn := false
		if v, ok := inQ[todayStart-900]; ok {
			lastIn = v
			hasPrevIn = true
		}
		var todayKWh, todayEur, shortfall float64
		pricedQ := 0
		usedForecast := false
		maxHeat := nullFloatPtr(cfg.MaxHeatKw)
		tOutLagNow = outdoorTempNow

		for q := todayStart; q < todayEnd; q += 900 {
			var qOut, qIn, dTin, qOcc float64
			if q <= currentQuarter {
				if v, ok := outQ[q]; ok {
					curOut = v
				} else if q == currentQuarter {
					curOut = outdoorTempNow
				}
				qOut = curOut
				if v, ok := inQ[q]; ok {
					qIn = v
					if hasPrevIn {
						dTin = (qIn - lastIn) / 0.25
						dTin = max(-5.0, min(5.0, dTin))
					}
					lastIn = qIn
					hasPrevIn = true
				} else {
					if q == currentQuarter {
						qIn = indoorTempNow
					} else {
						qIn = lastIn
					}
					dTin = 0
				}
				lagOut = ewmaStep(lagOut, qOut, 0.25, model.LagHours)
				qOcc = occForecast
				if occSource != "manual" {
					qOcc = occupancyFromIndoor(qIn, lagOut, unoccC, occC)
				}
			} else {
				if cfg.ForecastSource == "fmi" {
					if ft, ok := interpolateForecast(forecastRows, q); ok {
						qOut = ft
						usedForecast = true
					} else {
						qOut = outdoorTempNow
					}
				} else {
					qOut = outdoorTempNow
				}
				lagOut = ewmaStep(lagOut, qOut, 0.25, model.LagHours)
				qIn = tInForecast
				qOcc = occForecast
				dTin = 0
			}
			if q == currentQuarter {
				tOutLagNow = lagOut
			}
			in := powerInput{
				Timestamp: q,
				Tin:       qIn,
				ToutLag:   lagOut,
				DTinDt:    dTin,
				Latitude:  latPtr,
				Occupied:  qOcc,
				MaxHeatKW: maxHeat,
			}
			var kw float64
			if q > currentQuarter {
				kw, _ = model.predictCapped(in, &shortfall, 0.25)
			} else {
				kw, _ = model.predictPower(in)
			}
			kwh := kw * 0.25
			todayKWh += kwh
			if bd, _, ok := priceAt(cfg, allPrices, q); ok {
				todayEur += kwh * bd.AllInC / 100.0
				pricedQ++
			} else if expected != nil {
				todayEur += kwh * (*expected) / 100
			}
		}

		if usedForecast {
			burn.ForecastMode = "forecast"
		}
		occNow := occForecast
		if occSource != "manual" {
			occNow = occupancyFromIndoor(indoorTempNow, tOutLagNow, unoccC, occC)
		}
		nowKW, _ := model.predictPower(powerInput{
			Timestamp: now,
			Tin:       indoorTempNow,
			ToutLag:   tOutLagNow,
			Latitude:  latPtr,
			Occupied:  occNow,
			MaxHeatKW: maxHeat,
		})
		burn.NowKW = floatPtr(nowKW)
		if priceNowC != nil {
			burn.NowEurPerHour = floatPtr(nowKW * (*priceNowC) / 100.0)
		}

		if meterCovered >= todayEnd-todayStart && meterCovered > 0 {
			burn.Measured = true
			burn.TodayKWh = floatPtr(meterKWh)
			burn.PricedQuarters = meterPriced
			if expected != nil {
				meterEur += meterMissing * (*expected) / 100
			}
			if meterPriced == burn.TotalQuarters || expected != nil {
				burn.TodayEur = floatPtr(meterEur)
			}
		} else {
			burn.TodayKWh = floatPtr(todayKWh)
			burn.PricedQuarters = pricedQ
			if pricedQ == burn.TotalQuarters || expected != nil {
				burn.TodayEur = floatPtr(todayEur)
			}
		}

		// Trailing 30-day typical day comparison (weather factor * price factor = total factor).
		comp, err := a.computeTrailingComparison(ctx, cfg, model, outdoorMACs, indoorMACs, allPrices, todayStart, *burn.TodayKWh, burn.TodayEur)
		if err != nil {
			return energySnapshot{}, err
		}
		burn.Comparison = comp
		if comp != nil && basis == "recent price average" && burn.PricedQuarters == burn.TotalQuarters {
			expected = &comp.TypicalPriceC
			basis = "30-day model average"
		}
		outlook = buildOutlook(cfg, model, burn, allPrices, forecastRows, today, lagOut, shortfall, expected, basis, station)
	}

	if !hiddenRole && !sensorsReady && (burn.OutdoorAge != nil || len(forecastRows) > 0) {
		outdoor := outdoorTempNow
		if burn.OutdoorAge == nil {
			outdoor = forecastRows[0].Temperature
		}
		outlook = buildOutlook(cfg, model, &burnRate{OutdoorTemp: &outdoor}, allPrices, forecastRows, today, outdoor, 0, expected, basis, station)
	}
	// Build timing strip slots & recommendations from now to last known price.
	var tauChk *tauCheck
	if !hiddenRole {
		_ = json.Unmarshal([]byte(activeDB.Cooldown), &tauChk)
	}

	slots, timing := buildTiming(timingInput{
		Now:              now,
		Config:           cfg,
		Model:            model,
		Prices:           allPrices,
		Forecast:         forecastRows,
		SensorsReady:     sensorsReady,
		OutdoorTempNow:   outdoorTempNow,
		OutdoorLagNow:    tOutLagNow,
		IndoorTempNow:    indoorTempNow,
		ForecastIndoorC:  floatPtr(tInForecast),
		ForecastOccupied: occForecast,
		TauCheck:         tauChk,
	})

	priceSource := "fixed"
	if !cfg.FixedPriceC.Valid {
		shared, err := a.sharedPriceSource(ctx, cfg.Area)
		if err != nil {
			return energySnapshot{}, err
		}
		priceSource = shared
	}
	return energySnapshot{
		Outlook: outlook, Tips: tips, SpotOnly: !cfg.FixedPriceC.Valid && cfg.MarginC == 0 && cfg.TransferDayC == 0 && cfg.TransferNightC.Float64 == 0 && cfg.TaxC == 0,
		Enabled:          true,
		PublicVisible:    cfg.PublicVisible,
		Demo:             false,
		Now:              now,
		Timezone:         "Europe/Helsinki",
		Area:             cfg.Area,
		PriceSource:      priceSource,
		ForecastSource:   cfg.ForecastSource,
		PriceFeedError:   priceErr,
		ForecastError:    forecastErr,
		PricesUpdatedAt:  pricesUpdatedAt,
		ForecastIssuedAt: forecastIssuedAt,
		Prices:           slots,
		Burn:             burn,
		Timing:           timing,
		Model:            modelSum,
	}, nil
}

func (a *app) computeTrailingComparison(
	ctx context.Context,
	cfg db.EnergyConfig,
	model thermalModel,
	outdoorMACs, indoorMACs []string,
	allPrices []db.SpotPrice,
	todayStart int64,
	todayKWh float64,
	todayEur *float64,
) (*burnComparison, error) {
	if todayKWh <= 0 || todayEur == nil || *todayEur <= 0 {
		return nil, nil
	}
	start30 := time.Unix(todayStart, 0).In(helsinkiLoc).AddDate(0, 0, -30).Unix()
	outH, err := a.roleTempBuckets(ctx, outdoorMACs, start30-24*3600, todayStart, 3600)
	if err != nil {
		return nil, err
	}
	inH, err := a.roleTempBuckets(ctx, indoorMACs, start30, todayStart, 3600)
	if err != nil {
		return nil, err
	}
	maxHeat := nullFloatPtr(cfg.MaxHeatKw)
	latPtr := nullFloatPtr(cfg.Latitude)
	unoccC, occC := normalizeSetpoints(cfg.UnoccupiedTempC, cfg.OccupiedTempC)

	// Walk day by day across the trailing 30 Helsinki local days.
	var dayKWhs []float64
	var weightedPriceNum, weightedPriceDen float64

	// Initialize lag outdoor temp.
	lagOut := 0.0
	hasLag := false
	for h := start30 - 24*3600; h < start30; h += 3600 {
		if v, ok := outH[h]; ok {
			if !hasLag {
				lagOut = v
				hasLag = true
			} else {
				lagOut = ewmaStep(lagOut, v, 1.0, model.LagHours)
			}
		}
	}

	curDayEnd := todayStart
	var dayRanges [][2]int64
	for i := 0; i < 30; i++ {
		ds, de := helsinkiDayBounds(time.Unix(curDayEnd-3600, 0))
		dayRanges = append(dayRanges, [2]int64{ds, de})
		curDayEnd = ds
	}
	// Reverse to chronological order.
	for i, j := 0, len(dayRanges)-1; i < j; i, j = i+1, j-1 {
		dayRanges[i], dayRanges[j] = dayRanges[j], dayRanges[i]
	}

	for _, dr := range dayRanges {
		ds, de := dr[0], dr[1]
		var sumKWh, sumEur, pricedKWh float64
		hours := 0
		pricedHours := 0
		for h := ds; h < de; h += 3600 {
			oVal, okO := outH[h]
			iVal, okI := inH[h]
			if okO {
				if !hasLag {
					lagOut = oVal
					hasLag = true
				} else {
					lagOut = ewmaStep(lagOut, oVal, 1.0, model.LagHours)
				}
			}
			if !okO || !okI {
				continue
			}
			kwh, _ := model.predictPower(powerInput{
				Timestamp: h,
				Tin:       iVal,
				ToutLag:   lagOut,
				DTinDt:    0,
				Latitude:  latPtr,
				Occupied:  occupancyFromIndoor(iVal, lagOut, unoccC, occC),
				MaxHeatKW: maxHeat,
			})
			sumKWh += kwh
			hours++
			if c, ok := intervalAllInC(allPrices, h, h+3600, cfg); ok {
				sumEur += kwh * c / 100.0
				pricedKWh += kwh
				pricedHours++
			}
		}
		expectedHours := int((de - ds) / 3600)
		if hours < expectedHours-4 {
			continue
		}
		scale := float64(expectedHours) / float64(hours)
		dayKWh := sumKWh * scale
		dayKWhs = append(dayKWhs, dayKWh)
		if pricedHours >= hours-2 && pricedKWh > 0 {
			weightedPriceNum += sumEur * 100.0
			weightedPriceDen += pricedKWh
		}
	}
	if len(dayKWhs) < 20 || weightedPriceDen <= 0 {
		return nil, nil
	}
	typicalKWh := medianFloat(dayKWhs)
	typicalPriceC := weightedPriceNum / weightedPriceDen
	if typicalKWh <= 0 || typicalPriceC <= 0 {
		return nil, nil
	}
	todayWeightedC := (*todayEur * 100.0) / todayKWh
	wf := todayKWh / typicalKWh
	pf := todayWeightedC / typicalPriceC
	return &burnComparison{
		WeatherFactor: wf,
		PriceFactor:   pf,
		TotalFactor:   wf * pf,
		TypicalKWh:    typicalKWh,
		TypicalPriceC: typicalPriceC,
		TrailingDays:  len(dayKWhs),
	}, nil
}

// --- Model Fitting Engine (Section 5.2 & 5.3) ---

type hourlyJoin struct {
	Station       *float64
	NoSensor      bool
	HourStart     int64
	KWh           float64
	Tout          float64
	Tin           float64
	TinFirst      float64
	TinLast       float64
	MissingIndoor bool
}

type dailySample struct {
	Day       int64
	Date      string
	KWh       float64
	MeanTout  float64
	MeanTin   float64
	DeltaTin  float64
	HasIndoor bool
	Hours     []hourlyJoin
}

type fitOptions struct {
	ManualTargets, NoStays, StationOnly, RawStation bool
	MaxHeatKW                                       *float64
	Latitude                                        *float64
	UnoccupiedTempC                                 float64
	OccupiedTempC                                   float64
	DisableSolar                                    bool
	DisableOccupancy                                bool
}

func fitOptionsFromConfig(cfg db.EnergyConfig) fitOptions {
	unocc, occ := normalizeSetpoints(cfg.UnoccupiedTempC, cfg.OccupiedTempC)
	return fitOptions{
		Latitude:      nullFloatPtr(cfg.Latitude),
		ManualTargets: cfg.ManualTargets, MaxHeatKW: nullFloatPtr(cfg.MaxHeatKw),
		UnoccupiedTempC: unocc,
		OccupiedTempC:   occ,
	}
}

type fittedModelSpec struct {
	BaseKW             float64
	UAKWPerK           float64
	KneeC              *float64
	UAColdKWPerK       *float64
	CapacityKWhPerK    *float64
	LagHours           float64
	SolarGainKWPerKWM2 float64
	OccKW              float64
}

func (s fittedModelSpec) toThermalModel() thermalModel {
	return thermalModel{
		BaseKW:             s.BaseKW,
		UAKWPerK:           s.UAKWPerK,
		KneeC:              s.KneeC,
		UAColdKWPerK:       s.UAColdKWPerK,
		CapacityKWhPerK:    s.CapacityKWhPerK,
		LagHours:           s.LagHours,
		SolarGainKWPerKWM2: s.SolarGainKWPerKWM2,
		OccKW:              s.OccKW,
	}
}

// splitModelDays partitions n chronologically ordered days into train [0:trainEnd),
// validation [trainEnd:valEnd), and the untouched final ~20% test block [valEnd:n).
func splitModelDays(n int) (trainEnd, valEnd int) {
	if n <= 1 {
		return 0, n
	}
	valEnd = int(math.Floor(0.8 * float64(n)))
	if valEnd < 16 {
		valEnd = n - 4
	}
	if valEnd >= n {
		valEnd = n - 1
	}
	if valEnd < 2 {
		valEnd = max(1, n-1)
	}
	trainEnd = int(math.Floor(0.75 * float64(valEnd)))
	if trainEnd < 10 {
		trainEnd = max(1, valEnd-3)
	}
	if trainEnd >= valEnd {
		trainEnd = max(1, valEnd-1)
	}
	return trainEnd, valEnd
}

// aggregateDailySamples groups joined hourly samples into complete UTC days (>= 22 matched hours).
// Days lacking indoor coverage (< 22 indoor hours) fall back to unoccupiedTempC with HasIndoor=false.
func aggregateDailySamples(hours []hourlyJoin, unoccupiedTempC float64) ([]dailySample, float64) {
	if len(hours) == 0 {
		return nil, 0
	}
	if !isFinite(unoccupiedTempC) {
		unoccupiedTempC = defaultUnoccupiedTempC
	}
	sorted := append([]hourlyJoin(nil), hours...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].HourStart < sorted[j].HourStart })

	byDay := make(map[int64][]hourlyJoin)
	for _, h := range sorted {
		day := (h.HourStart / 86400) * 86400
		byDay[day] = append(byDay[day], h)
	}
	dayKeys := make([]int64, 0, len(byDay))
	for d, hs := range byDay {
		if len(hs) >= 22 {
			dayKeys = append(dayKeys, d)
		}
	}
	sort.Slice(dayKeys, func(i, j int) bool { return dayKeys[i] < dayKeys[j] })

	days := make([]dailySample, 0, len(dayKeys))
	minTout, maxTout := math.Inf(1), math.Inf(-1)
	for _, d := range dayKeys {
		hs := byDay[d]
		sort.Slice(hs, func(i, j int) bool { return hs[i].HourStart < hs[j].HourStart })
		var sumKWh, sumOut, sumIn float64
		var inCount int
		var firstIn, lastIn float64
		for _, h := range hs {
			sumKWh += h.KWh
			sumOut += h.Tout
			if !h.MissingIndoor {
				if inCount == 0 {
					firstIn = h.TinFirst
				}
				lastIn = h.TinLast
				sumIn += h.Tin
				inCount++
			}
		}
		n := float64(len(hs))
		scale := 24.0 / n
		mOut := sumOut / n
		hasIn := inCount >= 22
		mIn := unoccupiedTempC
		dTin := 0.0
		if hasIn {
			mIn = sumIn / float64(inCount)
			dTin = lastIn - firstIn
		}
		if mOut < minTout {
			minTout = mOut
		}
		if mOut > maxTout {
			maxTout = mOut
		}
		days = append(days, dailySample{
			Day:       d,
			Date:      time.Unix(d, 0).UTC().Format("2006-01-02"),
			KWh:       sumKWh * scale,
			MeanTout:  mOut,
			MeanTin:   mIn,
			DeltaTin:  dTin * scale,
			HasIndoor: hasIn,
			Hours:     hs,
		})
	}
	if len(days) == 0 {
		return days, 0
	}
	return days, maxTout - minTout
}

// computeLagMap computes causal EWMA lagged outdoor temperatures over sorted hours.
func computeLagMap(hours []hourlyJoin, lagHours float64) map[int64]float64 {
	lagByHour := make(map[int64]float64, len(hours))
	for i, h := range hours {
		if i == 0 || lagHours <= 0 {
			lagByHour[h.HourStart] = h.Tout
			continue
		}
		dtH := float64(h.HourStart-hours[i-1].HourStart) / 3600.0
		if dtH <= 0 || dtH > 48 {
			lagByHour[h.HourStart] = h.Tout
		} else {
			lagByHour[h.HourStart] = ewmaStep(lagByHour[hours[i-1].HourStart], h.Tout, dtH, lagHours)
		}
	}
	return lagByHour
}

// weeklyCVRMSE aggregates daily actual and predicted kWh by ISO week (requiring >= 5 days)
// and returns CV(RMSE) in percent along with the count of qualifying weeks.
func weeklyCVRMSE(days []dailySample, actual, pred []float64) (*float64, int) {
	if len(days) == 0 || len(days) != len(actual) || len(days) != len(pred) {
		return nil, 0
	}
	type wkAcc struct {
		act, pred float64
		count     int
	}
	byWeek := make(map[int]*wkAcc)
	var keys []int
	for i, d := range days {
		yr, wk := time.Unix(d.Day, 0).UTC().ISOWeek()
		key := yr*100 + wk
		acc := byWeek[key]
		if acc == nil {
			acc = &wkAcc{}
			byWeek[key] = acc
			keys = append(keys, key)
		}
		acc.act += actual[i]
		acc.pred += pred[i]
		acc.count++
	}
	sort.Ints(keys)
	var wa, wp []float64
	for _, k := range keys {
		acc := byWeek[k]
		if acc.count >= 5 {
			wa = append(wa, acc.act)
			wp = append(wp, acc.pred)
		}
	}
	if len(wa) < 2 {
		return nil, len(wa)
	}
	meanA := meanSlice(wa)
	if meanA <= 0 {
		return nil, len(wa)
	}
	cv := (rmseSlice(wa, wp) / meanA) * 100.0
	return &cv, len(wa)
}

// baseLoadKWh estimates the hourly use that is not heating from the quietest
// hours: the 5th percentile of metered hours.
func baseLoadKWh(days []dailySample) float64 {
	var all []float64
	for _, d := range days {
		for _, h := range d.Hours {
			all = append(all, h.KWh)
		}
	}
	return percentile(all, 5)
}

func reachedCap(d dailySample, capKW *float64, baseKWh float64) bool {
	if capKW == nil {
		return false
	}
	for _, h := range d.Hours {
		if h.KWh-baseKWh >= *capKW {
			return true
		}
	}
	return false
}

// predictDailyWithLag explains past days from measured indoor temperatures, which
// already show any time the heaters fell short, so each hour is simply capped.
// Buildings cool with time constants of hours to weeks; beyond this range a fitted
// heat capacity is noise in the daily temperature changes.
const (
	minTauHours = 2.0
	maxTauHours = 500.0
)

func predictDailyWithLag(m thermalModel, lagByHour map[int64]float64, days []dailySample, opts fitOptions) []float64 {
	unocc, occ := normalizeSetpoints(opts.UnoccupiedTempC, opts.OccupiedTempC)
	preds := make([]float64, len(days))
	for i, ds := range days {
		var sumKW float64
		dTinDt := 0.0
		if ds.HasIndoor {
			dTinDt = ds.DeltaTin / 24.0
		}
		for _, h := range ds.Hours {
			toutL, ok := lagByHour[h.HourStart]
			if !ok {
				toutL = h.Tout
			}
			tin := unocc
			occVal := 0.0
			if ds.HasIndoor && !h.MissingIndoor {
				tin = h.Tin
				occVal = occupancyFromIndoor(tin, toutL, unocc, occ)
			}
			kw, _ := m.predictPower(powerInput{
				Timestamp: h.HourStart,
				Tin:       tin,
				ToutLag:   toutL,
				DTinDt:    dTinDt,
				Latitude:  opts.Latitude,
				Occupied:  occVal,
				MaxHeatKW: opts.MaxHeatKW,
			})
			sumKW += kw
		}
		preds[i] = sumKW * (24.0 / float64(len(ds.Hours)))
	}
	return preds
}

// predictDailyModel evaluates a thermalModel across daily samples using the unified predictPower
// function and causal EWMA lag warmed up over hours.
func predictDailyModel(m thermalModel, hours []hourlyJoin, days []dailySample, opts fitOptions) []float64 {
	sorted := append([]hourlyJoin(nil), hours...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].HourStart < sorted[j].HourStart })
	lagByHour := computeLagMap(sorted, m.LagHours)
	return predictDailyWithLag(m, lagByHour, days, opts)
}

type dayLagFeatures struct {
	dtObs     []float64
	coldObs   []float64
	dtUnocc   []float64
	coldUnocc []float64
	dtOcc     []float64
	coldOcc   []float64
	occHours  []float64
}

type trainingFold struct {
	days                    []dailySample
	opts                    fitOptions
	lagMaps                 map[float64]map[int64]float64
	offsets                 stationOffsets
	learnedLow, learnedHigh *float64
	fit                     func(float64, *float64, bool, bool, []int) (fittedModelSpec, bool)
}

func prepareFold(hours []hourlyJoin, raw []dailySample, opts fitOptions, indices []int) trainingFold {
	training := make([]dailySample, len(indices))
	for k, i := range indices {
		training[k] = raw[i]
	}
	var offsets stationOffsets
	if !opts.RawStation {
		offsets = calibrateStation(training)
	}
	sortedHours := offsets.apply(hours, opts.StationOnly)
	days, _ := aggregateDailySamples(sortedHours, opts.UnoccupiedTempC)
	for k, i := range indices {
		training[k] = days[i]
	}
	low, high := learnTargets(training)
	if low != nil && !opts.ManualTargets {
		opts.UnoccupiedTempC, opts.OccupiedTempC = *low, *high
	}
	unoccC, occC := opts.UnoccupiedTempC, opts.OccupiedTempC
	useSolar := !opts.DisableSolar && opts.Latitude != nil
	lagMaps := make(map[float64]map[int64]float64)

	type featKey struct {
		lag     float64
		hasKnee bool
		knee    float64
	}
	featCache := make(map[featKey]*dayLagFeatures)
	getFeatures := func(lag float64, knee *float64) *dayLagFeatures {
		key := featKey{lag: lag}
		if knee != nil {
			key.hasKnee = true
			key.knee = *knee
		}
		if cached, ok := featCache[key]; ok {
			return cached
		}
		if lagMaps[lag] == nil {
			lagMaps[lag] = computeLagMap(sortedHours, lag)
		}
		lagByHour := lagMaps[lag]
		n := len(days)
		f := &dayLagFeatures{
			dtObs:     make([]float64, n),
			coldObs:   make([]float64, n),
			dtUnocc:   make([]float64, n),
			coldUnocc: make([]float64, n),
			dtOcc:     make([]float64, n),
			coldOcc:   make([]float64, n),
			occHours:  make([]float64, n),
		}
		addDT := func(target, toutL float64, dtAcc, coldAcc *float64) {
			if target > toutL {
				*dtAcc += target - toutL
				if knee != nil && toutL < *knee {
					span := min(*knee, target) - toutL
					if span > 0 {
						*coldAcc += span
					}
				}
			}
		}
		for i, ds := range days {
			var dtO, cO, dtU, cU, dtOc, cOc, occH float64
			for _, h := range ds.Hours {
				toutL := lagByHour[h.HourStart]
				tinObs := unoccC
				if ds.HasIndoor && !h.MissingIndoor {
					tinObs = h.Tin
					occH += occupancyFromIndoor(h.Tin, toutL, unoccC, occC)
				}
				addDT(tinObs, toutL, &dtO, &cO)
				addDT(unoccC, toutL, &dtU, &cU)
				addDT(occC, toutL, &dtOc, &cOc)
			}
			scale := 24.0 / float64(len(ds.Hours))
			f.dtObs[i] = dtO * scale
			f.coldObs[i] = cO * scale
			f.dtUnocc[i] = dtU * scale
			f.coldUnocc[i] = cU * scale
			f.dtOcc[i] = dtOc * scale
			f.coldOcc[i] = cOc * scale
			f.occHours[i] = occH * scale
		}
		featCache[key] = f
		return f
	}

	yAll := make([]float64, len(days))
	irrad24 := make([]float64, len(days))
	for i, d := range days {
		yAll[i] = d.KWh
		if useSolar {
			irrad24[i] = 24.0 * solarMeanIrradianceKWM2(d.Day, opts.Latitude)
		}
	}

	fitCandidateSpec := func(lag float64, knee *float64, wantOccKW, useC bool, indices []int) (fittedModelSpec, bool) {
		f := getFeatures(lag, knee)
		m := len(indices)
		if m < 10 {
			return fittedModelSpec{}, false
		}
		ySub := make([]float64, m)
		occDays, unoccDays := 0, 0
		hasMissing := false
		for k, i := range indices {
			ySub[k] = yAll[i]
			if !days[i].HasIndoor {
				hasMissing = true
				continue
			}
			if f.occHours[i] >= 12.0 {
				occDays++
			} else if days[i].MeanTout < 5 {
				unoccDays++
			}
		}
		canOccKW := wantOccKW && !opts.DisableOccupancy && occDays >= 5 && unoccDays >= 5
		canEM := !opts.DisableOccupancy && hasMissing

		pOcc := make([]float64, m)
		pi := 0.25
		if canEM {
			for k, i := range indices {
				if !days[i].HasIndoor {
					pOcc[k] = pi
				}
			}
		}

		solveGivenP := func(pVec []float64) (fittedModelSpec, bool) {
			active := make([]bool, m)
			for k := range active {
				active[k] = true
			}
			var spec fittedModelSpec
			maxAS := 1
			if useSolar {
				maxAS = 5
			}
			for asIter := 0; asIter < maxAS; asIter++ {
				fitOnce := func(incBase, incSolar, incOcc, incC bool) (fittedModelSpec, bool) {
					rows := make([][]float64, m)
					for k, i := range indices {
						var row []float64
						if incBase {
							row = append(row, 24.0)
						}
						dti, coldi := f.dtObs[i], f.coldObs[i]
						if !days[i].HasIndoor {
							p := pVec[k]
							dti = (1.0-p)*f.dtUnocc[i] + p*f.dtOcc[i]
							coldi = (1.0-p)*f.coldUnocc[i] + p*f.coldOcc[i]
						}
						if active[k] {
							row = append(row, dti)
						} else {
							row = append(row, 0)
						}
						if knee != nil {
							if active[k] {
								row = append(row, coldi)
							} else {
								row = append(row, 0)
							}
						}
						if incSolar {
							if active[k] {
								row = append(row, -irrad24[i])
							} else {
								row = append(row, 0)
							}
						}
						if incOcc {
							if days[i].HasIndoor {
								row = append(row, f.occHours[i])
							} else {
								row = append(row, 24.0*pVec[k])
							}
						}
						if incC {
							if days[i].HasIndoor && active[k] {
								row = append(row, days[i].DeltaTin)
							} else {
								row = append(row, 0)
							}
						}
						rows[k] = row
					}
					beta, ok := fitHuberIRLS(rows, ySub)
					if !ok {
						return fittedModelSpec{}, false
					}
					idx := 0
					base := 0.0
					if incBase {
						base = beta[idx]
						idx++
					}
					ua := beta[idx]
					idx++
					var uaCold *float64
					if knee != nil {
						extra := beta[idx]
						idx++
						if extra <= 0 {
							return fittedModelSpec{}, false
						}
						v := ua + extra
						uaCold = &v
					}
					solarGain := 0.0
					if incSolar {
						solarGain = beta[idx]
						idx++
					}
					occKW := 0.0
					if incOcc {
						occKW = beta[idx]
						idx++
					}
					var capC *float64
					if incC {
						cVal := beta[idx]
						if tau := cVal / ua; cVal > 0.1 && cVal < 500 && tau >= minTauHours && tau <= maxTauHours {
							capC = &cVal
						} else {
							return fittedModelSpec{}, false
						}
					}
					if !isFinite(base) || !isFinite(ua) || ua <= 0 || !isFinite(solarGain) || !isFinite(occKW) {
						return fittedModelSpec{}, false
					}
					return fittedModelSpec{
						BaseKW:             base,
						UAKWPerK:           ua,
						KneeC:              knee,
						UAColdKWPerK:       uaCold,
						CapacityKWhPerK:    capC,
						LagHours:           lag,
						SolarGainKWPerKWM2: solarGain,
						OccKW:              occKW,
					}, true
				}

				incBase, incSolar, incOcc, incC := true, useSolar, canOccKW, useC
				cur, ok := fitOnce(incBase, incSolar, incOcc, incC)
				if !ok && incC {
					incC = false
					cur, ok = fitOnce(incBase, incSolar, incOcc, incC)
				}
				if !ok {
					return fittedModelSpec{}, false
				}
				for fix := 0; fix < 4; fix++ {
					changed := false
					if incSolar && cur.SolarGainKWPerKWM2 < 0 {
						incSolar = false
						changed = true
					}
					if incOcc && cur.OccKW < 0 {
						incOcc = false
						changed = true
					}
					if incBase && cur.BaseKW < 0 {
						incBase = false
						changed = true
					}
					if !changed {
						break
					}
					next, ok2 := fitOnce(incBase, incSolar, incOcc, incC)
					if !ok2 && incC {
						incC = false
						next, ok2 = fitOnce(incBase, incSolar, incOcc, incC)
					}
					if !ok2 {
						return fittedModelSpec{}, false
					}
					cur = next
				}
				spec = cur
				if !incSolar {
					break
				}
				extra := 0.0
				if knee != nil && spec.UAColdKWPerK != nil {
					extra = *spec.UAColdKWPerK - spec.UAKWPerK
				}
				activeCount := 0
				changedActive := false
				for k, i := range indices {
					dti, coldi := f.dtObs[i], f.coldObs[i]
					if !days[i].HasIndoor {
						p := pVec[k]
						dti = (1.0-p)*f.dtUnocc[i] + p*f.dtOcc[i]
						coldi = (1.0-p)*f.coldUnocc[i] + p*f.coldOcc[i]
					}
					heat := spec.UAKWPerK*dti + extra*coldi - spec.SolarGainKWPerKWM2*irrad24[i]
					if spec.CapacityKWhPerK != nil && days[i].HasIndoor {
						heat += *spec.CapacityKWhPerK * days[i].DeltaTin
					}
					on := heat > 0
					if on {
						activeCount++
					}
					if on != active[k] {
						changedActive = true
					}
					active[k] = on
				}
				if activeCount < 10 || !changedActive {
					break
				}
			}
			return spec, true
		}

		spec, ok := solveGivenP(pOcc)
		if !ok {
			return fittedModelSpec{}, false
		}
		if canEM {
			for emIter := 0; emIter < 5; emIter++ {
				var obsDays []dailySample
				for _, i := range indices {
					if days[i].HasIndoor {
						obsDays = append(obsDays, days[i])
					}
				}
				sigma := 15.0
				if len(obsDays) >= 15 {
					op := predictDailyWithLag(spec.toThermalModel(), lagMaps[lag], obsDays, opts)
					absRes := make([]float64, len(obsDays))
					for k, d := range obsDays {
						absRes[k] = math.Abs(d.KWh - op[k])
					}
					sigma = max(5.0, medianFloat(absRes)*1.4826)
				}
				extra := 0.0
				if knee != nil && spec.UAColdKWPerK != nil {
					extra = *spec.UAColdKWPerK - spec.UAKWPerK
				}
				newP := make([]float64, m)
				var sumP float64
				var cntM int
				for k, i := range indices {
					if days[i].HasIndoor {
						continue
					}
					if f.dtOcc[i]-f.dtUnocc[i] < 24.0 {
						newP[k] = pi
						continue
					}
					cntM++
					mu0 := 24.0*max(0.0, spec.BaseKW) + max(0.0, spec.UAKWPerK*f.dtUnocc[i]+extra*f.coldUnocc[i]-spec.SolarGainKWPerKWM2*irrad24[i])
					mu1 := 24.0*(max(0.0, spec.BaseKW)+max(0.0, spec.OccKW)) + max(0.0, spec.UAKWPerK*f.dtOcc[i]+extra*f.coldOcc[i]-spec.SolarGainKWPerKWM2*irrad24[i])
					d0 := min(math.Abs(ySub[k]-mu0)/sigma, 3.0)
					d1 := min(math.Abs(ySub[k]-mu1)/sigma, 3.0)
					ll0 := math.Log(max(1e-6, 1.0-pi)) - 0.5*d0*d0
					ll1 := math.Log(max(1e-6, pi)) - 0.5*d1*d1
					mx := max(ll0, ll1)
					p1 := math.Exp(ll1-mx) / (math.Exp(ll0-mx) + math.Exp(ll1-mx))
					newP[k] = p1
					sumP += p1
				}
				if cntM > 0 {
					pi = max(0.05, min(0.65, sumP/float64(cntM)))
				}
				next, ok2 := solveGivenP(newP)
				if !ok2 {
					break
				}

				spec = next
			}
		}
		return spec, true
	}

	return trainingFold{days, opts, lagMaps, offsets, low, high, fitCandidateSpec}
}

// fitFromHourly aggregates joined hourly samples into UTC days, chooses lag, optional occupancy
// load and optional cold knee on a chronological validation block (minimising weekly CV(RMSE)
// without sacrificing daily error), refits on train+validation, and evaluates out-of-sample
// metrics on the untouched final 20% test block.
func fitFromHourly(hours []hourlyJoin, opts fitOptions) (*modelFitResult, error) {
	if len(hours) == 0 {
		return &modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Insufficient data: no overlapping meter readings and outdoor sensor hours found.",
			DailyPoints:  []modelDailyPoint{},
		}, nil
	}
	unoccC, occC := normalizeSetpoints(opts.UnoccupiedTempC, opts.OccupiedTempC)
	opts.UnoccupiedTempC = unoccC
	opts.OccupiedTempC = occC

	sortedHours := append([]hourlyJoin(nil), hours...)
	sort.Slice(sortedHours, func(i, j int) bool { return sortedHours[i].HourStart < sortedHours[j].HourStart })

	days, toutSpan := aggregateDailySamples(sortedHours, unoccC)
	if len(days) < 21 || toutSpan < 10.0 {
		return &modelFitResult{
			OK:           false,
			Insufficient: true,
			Message: fmt.Sprintf(
				"Insufficient data: need at least 21 complete joined days (have %d) and 10 °C outdoor temperature span (have %.1f °C).",
				len(days), toutSpan,
			),
			DailyPoints: []modelDailyPoint{},
		}, nil
	}

	lagCandidates := []float64{0, 3, 6, 12, 24}
	trainEnd, valEnd := splitModelDays(len(days))

	canFitCIdx := func(indices []int) bool {
		var dTin []float64
		for _, i := range indices {
			if days[i].HasIndoor {
				dTin = append(dTin, days[i].DeltaTin)
			}
		}
		return len(dTin) >= 15 && stdDev(dTin) >= 0.15
	}

	// A day on which heating reached the heater cap only says demand was at
	// least that high, so the regression leaves it out.
	baseKWh := baseLoadKWh(days)
	rangeIndices := func(lo, hi int) []int {
		out := make([]int, 0, hi-lo)
		for i := lo; i < hi; i++ {
			if !reachedCap(days[i], opts.MaxHeatKW, baseKWh) {
				out = append(out, i)
			}
		}
		return out
	}

	yAll := make([]float64, len(days))
	for i, d := range days {
		yAll[i] = d.KWh
	}
	// Build validation folds strictly inside days[:valEnd] (never touching the final 20% test block).
	// For datasets with >= 56 pre-test days, use 4 contiguous seasonal blocks so hyperparameter
	// selection is not biased by a single summer or winter slice.
	type valFold struct {
		data     trainingFold
		trainIdx []int
		valDays  []dailySample
		canC     bool
	}
	var folds []valFold
	addFold := func(lo, hi int) {
		train := append(rangeIndices(0, lo), rangeIndices(hi, valEnd)...)
		f := prepareFold(sortedHours, days, opts, train)
		folds = append(folds, valFold{data: f, trainIdx: train, valDays: f.days[lo:hi], canC: canFitCIdx(train)})
	}
	if valEnd >= 56 {
		for k := range 4 {
			addFold(k*valEnd/4, (k+1)*valEnd/4)
		}
	} else {
		addFold(trainEnd, valEnd)
	}
	// Step 1: Grid-search lag and optional occupancy load across validation folds.
	// Minimise pooled out-of-fold weekly CV(RMSE) among candidates within 2% of best daily CV(RMSE) and daily MAE.
	type valCandidate struct {
		lag       float64
		wantOccKW bool
		knee      *float64
		dailyMAE  float64
		dailyCV   float64
		weeklyCV  float64
		hasWeekly bool
	}
	occChoices := []bool{false}
	if !opts.DisableOccupancy {
		occChoices = []bool{false, true}
	}

	scoreConfig := func(lag float64, knee *float64, wantOccKW bool) (valCandidate, bool) {
		var oofDays []dailySample
		var oofY, oofP []float64
		for _, fl := range folds {
			if knee != nil {
				coldTr, coldVa := 0, 0
				for _, i := range fl.trainIdx {
					if fl.data.days[i].MeanTout < *knee {
						coldTr++
					}
				}
				for _, d := range fl.valDays {
					if d.MeanTout < *knee {
						coldVa++
					}
				}
				if coldVa > 0 && coldTr < 5 {
					return valCandidate{}, false
				}
			}
			spec, ok := fl.data.fit(lag, knee, wantOccKW, fl.canC, fl.trainIdx)
			if !ok {
				return valCandidate{}, false
			}
			vp := forecastDays(spec.toThermalModel(), fl.data.lagMaps[lag], fl.valDays, fl.data.opts)
			oofDays = append(oofDays, fl.valDays...)
			for k, d := range fl.valDays {
				oofY = append(oofY, d.KWh)
				oofP = append(oofP, vp[k])
			}
		}
		if len(oofY) == 0 {
			return valCandidate{}, false
		}
		dMAE := maeSlice(oofY, oofP)
		meanY := meanSlice(oofY)
		dCV := math.Inf(1)
		if meanY > 0 {
			dCV = (rmseSlice(oofY, oofP) / meanY) * 100.0
		}
		wCVPtr, nw := weeklyCVRMSE(oofDays, oofY, oofP)
		vc := valCandidate{
			lag:       lag,
			wantOccKW: wantOccKW,
			knee:      knee,
			dailyMAE:  dMAE,
			dailyCV:   dCV,
			weeklyCV:  math.Inf(1),
		}
		if wCVPtr != nil && nw >= 3 {
			vc.weeklyCV = *wCVPtr
			vc.hasWeekly = true
		}
		return vc, true
	}

	var cands []valCandidate
	minDailyMAE := math.Inf(1)
	minDailyCV := math.Inf(1)
	anyWeekly := false
	for _, lag := range lagCandidates {
		for _, wantOcc := range occChoices {
			vc, ok := scoreConfig(lag, nil, wantOcc)
			if !ok {
				continue
			}
			if vc.dailyMAE < minDailyMAE {
				minDailyMAE = vc.dailyMAE
			}
			if vc.dailyCV < minDailyCV {
				minDailyCV = vc.dailyCV
			}
			if vc.hasWeekly {
				anyWeekly = true
			}
			cands = append(cands, vc)
		}
	}
	if len(cands) == 0 {
		return &modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Insufficient data: the fit could not estimate heat loss and base load.",
			DailyPoints:  []modelDailyPoint{},
		}, nil
	}

	best := cands[0]
	foundBest := false
	for _, c := range cands {
		if c.dailyMAE > 1.02*minDailyMAE || c.dailyCV > 1.02*minDailyCV {
			continue
		}
		if !foundBest {
			best = c
			foundBest = true
			continue
		}
		if anyWeekly {
			if c.weeklyCV < best.weeklyCV-1e-9 || (math.Abs(c.weeklyCV-best.weeklyCV) <= 1e-9 && c.dailyMAE < best.dailyMAE) {
				best = c
			}
		} else if c.dailyMAE < best.dailyMAE {
			best = c
		}
	}
	if !foundBest {
		for _, c := range cands[1:] {
			if c.dailyMAE < best.dailyMAE {
				best = c
			}
		}
	}
	bestLinear := best

	tvIdx := rangeIndices(0, valEnd)
	eval := prepareFold(sortedHours, days, opts, tvIdx)
	// Step 2: Optional cold knee grid search around -15 °C on validation (> 5% improvement, guarding daily error).
	var selectedKnee *float64
	kneeCandidates := []float64{-12, -15, -18}
	for _, k := range kneeCandidates {
		coldTotal := 0
		for _, d := range eval.days[:valEnd] {
			if d.MeanTout < k {
				coldTotal++
			}
		}
		if coldTotal < 7 {
			continue
		}
		kVal := k
		vc, ok := scoreConfig(bestLinear.lag, &kVal, bestLinear.wantOccKW)
		if !ok {
			continue
		}
		if vc.dailyMAE > 1.02*minDailyMAE || vc.dailyCV > 1.02*minDailyCV {
			continue
		}
		improved := false
		if anyWeekly && bestLinear.hasWeekly && vc.hasWeekly {
			improved = vc.weeklyCV < 0.95*bestLinear.weeklyCV && vc.weeklyCV < best.weeklyCV
		} else {
			improved = vc.dailyMAE < 0.95*bestLinear.dailyMAE && vc.dailyMAE < best.dailyMAE
		}
		if improved {
			best = vc
			selectedKnee = &kVal
		}
	}

	// Step 3: Refit chosen specification on train+validation and evaluate on untouched final test block.
	canFitCTV := canFitCIdx(tvIdx)
	fitCandidateSpec := eval.fit
	evalSpec, ok := fitCandidateSpec(bestLinear.lag, selectedKnee, bestLinear.wantOccKW, canFitCTV, tvIdx)
	if !ok && selectedKnee != nil {
		selectedKnee = nil
		evalSpec, ok = fitCandidateSpec(bestLinear.lag, nil, bestLinear.wantOccKW, canFitCTV, tvIdx)
	}
	if !ok {
		evalSpec, ok = fitCandidateSpec(0, nil, false, canFitCTV, tvIdx)
		if !ok {
			return &modelFitResult{
				OK:           false,
				Insufficient: true,
				Message:      "Insufficient data: regression did not converge on train+validation split.",
				DailyPoints:  []modelDailyPoint{},
			}, nil
		}
	}

	holdoutDays := eval.days[valEnd:]
	holdoutY := yAll[valEnd:]
	holdoutP := predictDailyWithLag(evalSpec.toThermalModel(), eval.lagMaps[evalSpec.LagHours], holdoutDays, eval.opts)
	holdoutRMSE := rmseSlice(holdoutY, holdoutP)
	holdoutMean := meanSlice(holdoutY)
	cvRMSE := 0.0
	if holdoutMean > 0 {
		cvRMSE = (holdoutRMSE / holdoutMean) * 100.0
	}
	holdoutR2 := r2Slice(holdoutY, holdoutP)
	holdoutWeeklyCV, _ := weeklyCVRMSE(holdoutDays, holdoutY, holdoutP)

	fp := forecastDays(evalSpec.toThermalModel(), eval.lagMaps[evalSpec.LagHours], holdoutDays, eval.opts)
	var daily *float64
	if holdoutMean > 0 {
		daily = floatPtr(100 * rmseSlice(holdoutY, fp) / holdoutMean)
	}
	weekly, _ := weeklyCVRMSE(holdoutDays, holdoutY, fp)
	dayBand, weekBand := forecastBands(holdoutDays, holdoutY, fp)
	// Step 4: Refit winning specification on all days for final deployed coefficients & residuals.
	allIdx := rangeIndices(0, len(days))
	full := prepareFold(sortedHours, days, opts, allIdx)
	fitCandidateSpec = full.fit
	days = full.days
	finalSpec, ok := fitCandidateSpec(evalSpec.LagHours, evalSpec.KneeC, bestLinear.wantOccKW, canFitCIdx(allIdx), allIdx)
	if !ok && evalSpec.KneeC != nil {
		finalSpec, ok = fitCandidateSpec(evalSpec.LagHours, nil, bestLinear.wantOccKW, canFitCIdx(allIdx), allIdx)
	}
	if !ok {
		finalSpec = evalSpec
	}
	allPreds := predictDailyWithLag(finalSpec.toThermalModel(), full.lagMaps[finalSpec.LagHours], days, full.opts)
	fullR2 := r2Slice(yAll, allPreds)
	fullRMSE := rmseSlice(yAll, allPreds)
	fullMean := meanSlice(yAll)
	fullCVRMSE := 0.0
	if fullMean > 0 {
		fullCVRMSE = (fullRMSE / fullMean) * 100.0
	}
	fullWeeklyCV, _ := weeklyCVRMSE(days, yAll, allPreds)

	residuals := make([]float64, len(days))
	for i := range days {
		residuals[i] = yAll[i] - allPreds[i]
	}
	resSD := sampleStdDev(residuals)

	dailyPts := make([]modelDailyPoint, len(days))
	for i, d := range days {
		z := 0.0
		if resSD > 0 {
			z = residuals[i] / resSD
		}
		dailyPts[i] = modelDailyPoint{
			Day:          d.Day,
			Date:         d.Date,
			ActualKWh:    d.KWh,
			PredictedKWh: allPreds[i],
			ResidualKWh:  residuals[i],
			ZScore:       z,
			Flagged:      math.Abs(z) > 3.0,
			MeanTout:     d.MeanTout,
			MeanTin:      d.MeanTin,
			Holdout:      i >= valEnd,
		}
	}

	fittedFrom := days[0].Day
	fittedTo := days[len(days)-1].Day + 86400
	dayCount := int64(len(days))
	tm := thermalModel{
		Kind:               "fit",
		FittedFrom:         &fittedFrom,
		FittedTo:           &fittedTo,
		BaseKW:             finalSpec.BaseKW,
		UAKWPerK:           finalSpec.UAKWPerK,
		KneeC:              finalSpec.KneeC,
		UAColdKWPerK:       finalSpec.UAColdKWPerK,
		CapacityKWhPerK:    finalSpec.CapacityKWhPerK,
		LagHours:           finalSpec.LagHours,
		SolarGainKWPerKWM2: finalSpec.SolarGainKWPerKWM2,
		OccKW:              finalSpec.OccKW,
		ResidualSDKWhDay:   &resSD,
		R2:                 &fullR2,
		CVRMSE:             &cvRMSE,
		WeeklyCVRMSE:       holdoutWeeklyCV,
		ForecastDaily:      daily, ForecastWeekly: weekly, DailyBandPct: dayBand, WeeklyBandPct: weekBand,
		LearnedLow: full.learnedLow, LearnedHigh: full.learnedHigh,
		Days:   &dayCount,
		Active: false,
	}
	sum := tm.summary()
	msg := fmt.Sprintf("Fitted on %d days. Errors use the most recent %d days held back for testing.", len(days), len(holdoutDays))
	return &modelFitResult{
		offsets: full.offsets, validationDays: holdoutDays, explaining: holdoutP, forecasting: fp,
		OK:               true,
		Insufficient:     false,
		Message:          msg,
		Candidate:        &sum,
		HoldoutR2:        &holdoutR2,
		HoldoutRMSE:      &holdoutRMSE,
		FullCVRMSE:       &fullCVRMSE,
		FullWeeklyCVRMSE: fullWeeklyCV,
		DailyPoints:      dailyPts,
	}, nil
}

// fitHuberIRLS solves min Σ ρ_Huber(y_i - X_i β) via Iteratively Reweighted Least Squares.
func fitHuberIRLS(X [][]float64, y []float64) ([]float64, bool) {
	n := len(y)
	if n == 0 || len(X) != n || len(X[0]) == 0 {
		return nil, false
	}
	p := len(X[0])
	w := make([]float64, n)
	for i := range w {
		w[i] = 1.0
	}
	absRes := make([]float64, n)
	A := make([][]float64, p)
	buf := make([]float64, p*(p+1))
	for i := range A {
		A[i] = buf[i*(p+1) : (i+1)*(p+1)]
	}
	var beta []float64
	for iter := 0; iter < 20; iter++ {
		next, ok := solveWeightedOLSInto(A, X, y, w, p)
		if !ok {
			return nil, false
		}
		if beta != nil {
			maxDiff := 0.0
			for j := range next {
				if d := math.Abs(next[j] - beta[j]); d > maxDiff {
					maxDiff = d
				}
			}
			beta = next
			if maxDiff < 1e-7 {
				break
			}
		} else {
			beta = next
		}
		for i := 0; i < n; i++ {
			var pred float64
			xi := X[i]
			for j := 0; j < p; j++ {
				pred += xi[j] * beta[j]
			}
			absRes[i] = math.Abs(y[i] - pred)
		}
		mad := medianFloat(absRes) * 1.4826
		if mad < 1e-6 {
			break
		}
		delta := 1.345 * mad
		for i, r := range absRes {
			if r <= delta {
				w[i] = 1.0
			} else {
				w[i] = delta / r
			}
		}
	}
	return beta, beta != nil
}

func solveWeightedOLSInto(A [][]float64, X [][]float64, y, w []float64, p int) ([]float64, bool) {
	for r := 0; r < p; r++ {
		clear(A[r])
	}
	for i := range y {
		wi := w[i]
		xi := X[i]
		yi := y[i]
		for r := 0; r < p; r++ {
			wXr := wi * xi[r]
			Ar := A[r]
			for c := r; c < p; c++ {
				Ar[c] += wXr * xi[c]
			}
			Ar[p] += wXr * yi
		}
	}
	for r := 0; r < p; r++ {
		for c := 0; c < r; c++ {
			A[r][c] = A[c][r]
		}
	}
	return solveLinearSystem(A, p)
}

func solveLinearSystem(A [][]float64, p int) ([]float64, bool) {
	for col := 0; col < p; col++ {
		pivRow := col
		pivMax := math.Abs(A[col][col])
		for r := col + 1; r < p; r++ {
			if v := math.Abs(A[r][col]); v > pivMax {
				pivMax = v
				pivRow = r
			}
		}
		if pivMax < 1e-12 || !isFinite(pivMax) {
			return nil, false
		}
		if pivRow != col {
			A[col], A[pivRow] = A[pivRow], A[col]
		}
		piv := A[col][col]
		for c := col; c <= p; c++ {
			A[col][c] /= piv
		}
		for r := 0; r < p; r++ {
			if r == col {
				continue
			}
			f := A[r][col]
			if f == 0 {
				continue
			}
			for c := col; c <= p; c++ {
				A[r][c] -= f * A[col][c]
			}
		}
	}
	out := make([]float64, p)
	for i := 0; i < p; i++ {
		if !isFinite(A[i][p]) {
			return nil, false
		}
		out[i] = A[i][p]
	}
	return out, true
}

func meanSlice(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

func medianFloat(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	cp := append([]float64(nil), xs...)
	sort.Float64s(cp)
	m := len(cp) / 2
	if len(cp)%2 == 0 {
		return 0.5 * (cp[m-1] + cp[m])
	}
	return cp[m]
}

func stdDev(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	m := meanSlice(xs)
	var ss float64
	for _, x := range xs {
		d := x - m
		ss += d * d
	}
	return math.Sqrt(ss / float64(len(xs)))
}

func sampleStdDev(xs []float64) float64 {
	if len(xs) < 2 {
		return stdDev(xs)
	}
	m := meanSlice(xs)
	var ss float64
	for _, x := range xs {
		d := x - m
		ss += d * d
	}
	return math.Sqrt(ss / float64(len(xs)-1))
}

func maeSlice(actual, pred []float64) float64 {
	if len(actual) == 0 {
		return 0
	}
	var sum float64
	for i := range actual {
		sum += math.Abs(actual[i] - pred[i])
	}
	return sum / float64(len(actual))
}

func rmseSlice(actual, pred []float64) float64 {
	if len(actual) == 0 {
		return 0
	}
	var ss float64
	for i := range actual {
		d := actual[i] - pred[i]
		ss += d * d
	}
	return math.Sqrt(ss / float64(len(actual)))
}

func r2Slice(actual, pred []float64) float64 {
	if len(actual) == 0 {
		return 0
	}
	m := meanSlice(actual)
	var ssRes, ssTot float64
	for i := range actual {
		d := actual[i] - pred[i]
		t := actual[i] - m
		ssRes += d * d
		ssTot += t * t
	}
	if ssTot <= 1e-12 {
		return 0
	}
	return 1.0 - ssRes/ssTot
}

// --- Store-backed joining, fitting, evaluation, period stats, and tau cross-check ---

func (a *app) roleMACs(ctx context.Context, gateway string) (outdoor []string, indoor []string, err error) {
	chosen, sensors, err := loadSensorSet(ctx, a.Queries, gateway)
	if err != nil {
		return nil, nil, err
	}
	chosen = chosen.visible(sensors)
	if chosen.outdoor != "" {
		outdoor = []string{chosen.outdoor}
	}
	return outdoor, chosen.indoor, nil
}

type sensorHourAgg struct {
	mean  float64
	first float64
	last  float64
	cov   float64
}

// hourlyCoveredTemps computes hourly temperature mean/first/last and time-covered fraction
// for a set of sensor MACs over [start, end). Gaps longer than maxGap count as uncovered.
func (s *store) hourlyCoveredTemps(ctx context.Context, macs []string, start, end, maxGap int64) (map[int64]sensorHourAgg, error) {
	out := make(map[int64]sensorHourAgg)
	if len(macs) == 0 || end <= start {
		return out, nil
	}
	if maxGap < 900 {
		maxGap = 900
	}
	placeholders := strings.Repeat("?,", len(macs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(macs)+2)
	for _, m := range macs {
		args = append(args, m)
	}
	args = append(args, start-maxGap, end+maxGap)
	rows, err := s.QueryContext(ctx, `SELECT mac, measured, temperature
		FROM readings
		WHERE mac IN (`+placeholders+`) AND measured >= ? AND measured <= ?
		ORDER BY mac, measured, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type samplePt struct {
		t int64
		v float64
	}
	byMac := make(map[string][]samplePt, len(macs))
	for rows.Next() {
		var mac string
		var t int64
		var v float64
		if err := rows.Scan(&mac, &t, &v); err != nil {
			return nil, err
		}
		byMac[mac] = append(byMac[mac], samplePt{t, v})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Accumulate per-hour stats across all sensors with >= 75% coverage.
	type accum struct {
		sumMean, sumFirst, sumLast float64
		count                      int
		maxCov                     float64
	}
	acc := make(map[int64]*accum)

	for _, pts := range byMac {
		if len(pts) == 0 {
			continue
		}
		// Walk hours that intersect this sensor's span.
		firstH := max((start/3600)*3600, ((pts[0].t)/3600)*3600)
		lastH := min(((end-1)/3600)*3600, ((pts[len(pts)-1].t)/3600)*3600)
		idx := 0
		for h := firstH; h <= lastH; h += 3600 {
			hEnd := h + 3600
			for idx < len(pts) && pts[idx].t < h {
				idx++
			}
			j := idx
			for j < len(pts) && pts[j].t < hEnd {
				j++
			}
			var segs []samplePt
			if idx < len(pts) && pts[idx].t == h {
				// Exact reading at h is added in the interior loop below.
			} else if idx > 0 && idx < len(pts) && pts[idx].t-pts[idx-1].t <= maxGap {
				frac := float64(h-pts[idx-1].t) / float64(pts[idx].t-pts[idx-1].t)
				v := pts[idx-1].v + frac*(pts[idx].v-pts[idx-1].v)
				segs = append(segs, samplePt{t: h, v: v})
			}
			for k := idx; k < j; k++ {
				segs = append(segs, pts[k])
			}
			if j > 0 && j < len(pts) && pts[j].t-pts[j-1].t <= maxGap {
				frac := float64(hEnd-pts[j-1].t) / float64(pts[j].t-pts[j-1].t)
				v := pts[j-1].v + frac*(pts[j].v-pts[j-1].v)
				segs = append(segs, samplePt{t: hEnd, v: v})
			}
			var covSec, area float64
			for k := 1; k < len(segs); k++ {
				dt := segs[k].t - segs[k-1].t
				if dt > 0 && dt <= maxGap {
					covSec += float64(dt)
					area += 0.5 * (segs[k-1].v + segs[k].v) * float64(dt)
				}
			}
			cov := covSec / 3600.0
			if cov < 0.75 || covSec <= 0 {
				continue
			}
			a := acc[h]
			if a == nil {
				a = &accum{}
				acc[h] = a
			}
			a.sumMean += area / covSec
			a.sumFirst += segs[0].v
			a.sumLast += segs[len(segs)-1].v
			a.count++
			if cov > a.maxCov {
				a.maxCov = cov
			}
		}
	}

	for h, a := range acc {
		if a.count > 0 {
			f := float64(a.count)
			out[h] = sensorHourAgg{
				mean:  a.sumMean / f,
				first: a.sumFirst / f,
				last:  a.sumLast / f,
				cov:   a.maxCov,
			}
		}
	}
	return out, nil
}

func (a *app) joinedMeterHours(ctx context.Context, gateway string) ([]hourlyJoin, []string, []string, error) {
	outdoorMACs, indoorMACs, err := a.roleMACs(ctx, gateway)
	if err != nil {
		return nil, nil, nil, err
	}

	meters, err := a.AllMeterReadings(ctx, gateway)
	if err != nil {
		return nil, outdoorMACs, indoorMACs, err
	}
	if len(meters) == 0 {
		return nil, outdoorMACs, indoorMACs, nil
	}
	// Aggregate meter readings to UTC hours (supports both 15-min and 60-min meter files).
	type hourMeter struct {
		kwh     float64
		covered int64
	}
	meterByHour := make(map[int64]*hourMeter)
	var minH, maxH int64
	for _, mr := range meters {
		h := (mr.Start / 3600) * 3600
		hm := meterByHour[h]
		if hm == nil {
			hm = &hourMeter{}
			meterByHour[h] = hm
		}
		hm.kwh += mr.Kwh
		hm.covered += mr.End - mr.Start
		if minH == 0 || h < minH {
			minH = h
		}
		if h+3600 > maxH {
			maxH = h + 3600
		}
	}
	settingsCfg, err := a.Settings(ctx)
	if err != nil {
		return nil, outdoorMACs, indoorMACs, err
	}
	maxGap := max(settingsCfg.Stale, int64(3600))
	if settingsCfg.RecordOnChange && settingsCfg.MaxIntervalSeconds > maxGap {
		maxGap = min(settingsCfg.MaxIntervalSeconds, int64(7200))
	}
	outHours, err := a.hourlyCoveredTemps(ctx, outdoorMACs, minH, maxH, maxGap)
	if err != nil {
		return nil, outdoorMACs, indoorMACs, err
	}
	var inHours map[int64]sensorHourAgg
	if len(indoorMACs) > 0 {
		inHours, err = a.hourlyCoveredTemps(ctx, indoorMACs, minH, maxH, maxGap)
		if err != nil {
			return nil, outdoorMACs, indoorMACs, err
		}
	}
	cfg, err := loadEnergyConfig(ctx, a.Queries, gateway)
	if err != nil {
		return nil, nil, nil, err
	}
	station, err := a.stationTemperatures(ctx, cfg, minH, maxH)
	if err != nil {
		return nil, nil, nil, err
	}
	joined := make([]hourlyJoin, 0, len(meterByHour))
	for h, hm := range meterByHour {
		if hm.covered < 2700 { // require >= 75% of hour in meter data
			continue
		}
		o, okO := outHours[h]
		st := station[h]
		if !okO {
			if st == nil {
				continue
			}
			o.mean = *st
		}
		in, okI := inHours[h]
		kwh := hm.kwh
		if hm.covered != 3600 {
			kwh = hm.kwh * (3600.0 / float64(hm.covered))
		}
		joined = append(joined, hourlyJoin{
			HourStart:     h,
			KWh:           kwh,
			Tout:          o.mean,
			Tin:           in.mean,
			TinFirst:      in.first,
			TinLast:       in.last,
			MissingIndoor: !okI, Station: st, NoSensor: !okO,
		})
	}
	sort.Slice(joined, func(i, j int) bool { return joined[i].HourStart < joined[j].HourStart })
	return joined, outdoorMACs, indoorMACs, nil
}

// computePeriodStats computes total kWh, kWh/HDD, and spot capture ratio for all imported meter data.
func (a *app) computePeriodStats(ctx context.Context, cfg db.EnergyConfig) (energyPeriodStats, error) {
	mStats, err := a.MeterReadingsStats(ctx, cfg.Gateway)
	if err != nil {
		return energyPeriodStats{}, err
	}
	res := energyPeriodStats{
		Count:    mStats.Count,
		Hours:    mStats.Hours,
		First:    mStats.FirstTs,
		Last:     mStats.LastTs,
		TotalKWh: mStats.TotalKwh,
	}
	if mStats.Count == 0 {
		return res, nil
	}
	meters, err := a.AllMeterReadings(ctx, cfg.Gateway)
	if err != nil {
		return res, err
	}
	var prices []db.SpotPrice
	if !cfg.FixedPriceC.Valid {
		prices, err = a.SpotPricesRange(ctx, db.SpotPricesRangeParams{
			Area:  cfg.Area,
			End:   mStats.FirstTs,
			Start: mStats.LastTs,
		})
		if err != nil {
			return res, err
		}
	}

	var wNum, wDen, avgSum float64
	var avgN int
	for _, mr := range meters {
		for _, q := range meterQuarters(mr, prices, cfg) {
			if q.priced {
				wNum += q.kwh * q.spotC
				wDen += q.kwh
				avgSum += q.spotC
				avgN++
			}
		}
	}
	if avgN > 0 && wDen > 0 && !cfg.FixedPriceC.Valid {
		wAvg := wNum / wDen
		mAvg := avgSum / float64(avgN)
		res.WeightedSpotC = floatPtr(wAvg)
		res.MarketAvgSpotC = floatPtr(mAvg)
		if mAvg > 0.01 {
			res.CaptureRatio = floatPtr(wAvg / mAvg)
		}
	}

	// kWh per heating degree day using outdoor sensor readings (base = mean indoor or 17 °C S17).
	outdoorMACs, indoorMACs, err := a.roleMACs(ctx, cfg.Gateway)
	if err != nil {
		return res, err
	}
	if len(outdoorMACs) > 0 {
		outH, err := a.roleTempBuckets(ctx, outdoorMACs, mStats.FirstTs, mStats.LastTs, 3600)
		if err != nil {
			return res, err
		}
		inH, err := a.roleTempBuckets(ctx, indoorMACs, mStats.FirstTs, mStats.LastTs, 3600)
		if err != nil {
			return res, err
		}
		baseTemp := 17.0
		if len(inH) > 0 {
			var s float64
			for _, v := range inH {
				s += v
			}
			baseTemp = s / float64(len(inH))
		}
		var totalHDD, matchedKWh float64
		for _, mr := range meters {
			h := (mr.Start / 3600) * 3600
			if o, ok := outH[h]; ok {
				b := baseTemp
				if iv, okI := inH[h]; okI {
					b = iv
				}
				durDays := float64(mr.End-mr.Start) / 86400.0
				totalHDD += max(0.0, b-o) * durDays
				matchedKWh += mr.Kwh
			}
		}
		if totalHDD >= 5.0 {
			res.KWhPerHDD = floatPtr(matchedKWh / totalHDD)
			res.HDDBaseC = floatPtr(baseTemp)
		}
	}
	return res, nil
}

func (a *app) evaluateSavedModel(ctx context.Context, m db.EnergyModel, cfg db.EnergyConfig) (*modelFitResult, error) {
	hours, _, _, err := a.joinedMeterHours(ctx, cfg.Gateway)
	if err != nil || len(hours) == 0 {
		return nil, err
	}
	tm := fromDBModel(m)
	sum := tm.summary()
	opts := fitOptionsFromConfig(effectiveTargets(cfg, tm))
	offsets := modelOffsets(m, cfg)
	hours = offsets.apply(hours, false)

	days, _ := aggregateDailySamples(hours, opts.UnoccupiedTempC)
	_, valEnd := splitModelDays(len(days))
	preds := predictDailyModel(tm, hours, days, opts)

	resSD := 0.0
	if tm.ResidualSDKWhDay != nil {
		resSD = *tm.ResidualSDKWhDay
	}
	actuals := make([]float64, len(days))
	pts := make([]modelDailyPoint, len(days))
	for idx, d := range days {
		actuals[idx] = d.KWh
		res := d.KWh - preds[idx]
		z := 0.0
		if resSD > 0 {
			z = res / resSD
		}
		pts[idx] = modelDailyPoint{
			Day:          d.Day,
			Date:         d.Date,
			ActualKWh:    d.KWh,
			PredictedKWh: preds[idx],
			ResidualKWh:  res,
			ZScore:       z,
			Flagged:      math.Abs(z) > 3.0,
			MeanTout:     d.MeanTout,
			MeanTin:      d.MeanTin,
			Holdout:      idx >= valEnd,
		}
	}
	var fullCVPtr *float64
	if len(days) > 0 {
		if meanAct := meanSlice(actuals); meanAct > 0 {
			v := (rmseSlice(actuals, preds) / meanAct) * 100.0
			fullCVPtr = &v
		}
	}
	fullWeeklyCV, _ := weeklyCVRMSE(days, actuals, preds)
	var tauChk *tauCheck
	_ = json.Unmarshal([]byte(m.Cooldown), &tauChk)
	pStats, _ := a.computePeriodStats(ctx, cfg)
	return &modelFitResult{
		OK:               true,
		Message:          fmt.Sprintf("Active model evaluated across %d days.", len(pts)),
		Candidate:        &sum,
		FullCVRMSE:       fullCVPtr,
		FullWeeklyCVRMSE: fullWeeklyCV,
		DailyPoints:      pts,
		TauCheck:         tauChk,
		PeriodStats:      &pStats,
	}, nil
}

// adminEnergyFitHandler handles POST /api/admin/energy/fit.
// Fits a candidate model and saves it inactive; models are never switched automatically.
func (a *app) adminEnergyFitHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	gw, err := a.resolveGateway(ctx, r, true)
	if err != nil {
		return err
	}
	cfg, err := loadEnergyConfig(ctx, a.Queries, gw.mac)
	if err != nil {
		return err
	}
	hours, outdoorMACs, indoorMACs, err := a.joinedMeterHours(ctx, gw.mac)
	if err != nil {
		return err
	}
	if len(outdoorMACs) == 0 && len(hours) == 0 {
		return respond(w, modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Choose an outdoor sensor or enable FMI and wait for station history before fitting.",
			DailyPoints:  []modelDailyPoint{},
		})
	}
	result, err := fitFromHourly(hours, fitOptionsFromConfig(cfg))
	if err != nil {
		return err
	}
	pStats, err := a.computePeriodStats(ctx, cfg)
	if err == nil {
		result.PeriodStats = &pStats
	}
	if !result.OK || result.Candidate == nil {
		return respond(w, result)
	}
	cand := result.Candidate
	opts := fitOptionsFromConfig(cfg)
	if !cfg.ManualTargets && cand.LearnedLow != nil {
		opts.UnoccupiedTempC, opts.OccupiedTempC = *cand.LearnedLow, *cand.LearnedHigh
	}
	result.TauCheck = meteredCooldown(result.offsets.apply(hours, false), *cand, opts)
	offsets, _ := json.Marshal(stationCalibration{cfg.ResolvedStation.Int64, result.offsets})
	cooldown, _ := json.Marshal(result.TauCheck)
	created := a.now().Unix()
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	if err := gw.requireCurrent(ctx, q); err != nil {
		return err
	}
	id, err := q.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
		Gateway:        gw.mac,
		StationOffsets: string(offsets), Cooldown: string(cooldown),
		Sensors:            sensorSet{strings.Join(outdoorMACs, ""), indoorMACs}.key(),
		ForecastDaily:      ptrNullFloat(cand.ForecastDaily),
		ForecastWeekly:     ptrNullFloat(cand.ForecastWeekly),
		DailyBandPct:       ptrNullFloat(cand.DailyBandPct),
		WeeklyBandPct:      ptrNullFloat(cand.WeeklyBandPct),
		LearnedLow:         ptrNullFloat(cand.LearnedLow),
		LearnedHigh:        ptrNullFloat(cand.LearnedHigh),
		Created:            created,
		Kind:               "fit",
		FittedFrom:         ptrNullInt(cand.FittedFrom),
		FittedTo:           ptrNullInt(cand.FittedTo),
		BaseKw:             cand.BaseKW,
		UaKwPerK:           cand.UAKWPerK,
		KneeC:              ptrNullFloat(cand.KneeC),
		UaColdKwPerK:       ptrNullFloat(cand.UAColdKWPerK),
		CapacityKwhPerK:    ptrNullFloat(cand.CapacityKWhPerK),
		LagHours:           cand.LagHours,
		SolarGainKwPerKwm2: cand.SolarGainKWPerKWM2,
		OccKw:              cand.OccKW,
		ResidualSdKwhDay:   ptrNullFloat(cand.ResidualSDKWhDay),
		R2:                 ptrNullFloat(cand.R2),
		CvRmse:             ptrNullFloat(cand.CVRMSE),
		WeeklyCvRmse:       ptrNullFloat(cand.WeeklyCVRMSE),
		Days:               ptrNullInt(cand.Days),
		Active:             false,
	})
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	cand.ID = id
	cand.Created = created
	return respond(w, result)
}
