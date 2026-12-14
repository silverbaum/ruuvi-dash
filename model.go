// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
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
	ID               int64
	Created          int64
	Kind             string
	FittedFrom       *int64
	FittedTo         *int64
	BaseKW           float64
	UAKWPerK         float64
	KneeC            *float64
	UAColdKWPerK     *float64
	CapacityKWhPerK  *float64
	LagHours         float64
	ResidualSDKWhDay *float64
	R2               *float64
	CVRMSE           *float64
	Days             *int64
	Active           bool
}

type energyModelSummary struct {
	ID               int64    `json:"id"`
	Created          int64    `json:"created"`
	Kind             string   `json:"kind"`
	FittedFrom       *int64   `json:"fittedFrom"`
	FittedTo         *int64   `json:"fittedTo"`
	BaseKW           float64  `json:"baseKW"`
	UAKWPerK         float64  `json:"uaKWPerK"`
	KneeC            *float64 `json:"kneeC"`
	UAColdKWPerK     *float64 `json:"uaColdKWPerK"`
	CapacityKWhPerK  *float64 `json:"capacityKWhPerK"`
	TauHours         *float64 `json:"tauHours"`
	LagHours         float64  `json:"lagHours"`
	ResidualSDKWhDay *float64 `json:"residualSDKWhDay"`
	R2               *float64 `json:"r2"`
	CVRMSE           *float64 `json:"cvRMSE"`
	Days             *int64   `json:"days"`
	Active           bool     `json:"active"`
}

func fromDBModel(m db.EnergyModel) thermalModel {
	return thermalModel{
		ID:               m.ID,
		Created:          m.Created,
		Kind:             m.Kind,
		FittedFrom:       nullIntPtr(m.FittedFrom),
		FittedTo:         nullIntPtr(m.FittedTo),
		BaseKW:           m.BaseKw,
		UAKWPerK:         m.UaKwPerK,
		KneeC:            nullFloatPtr(m.KneeC),
		UAColdKWPerK:     nullFloatPtr(m.UaColdKwPerK),
		CapacityKWhPerK:  nullFloatPtr(m.CapacityKwhPerK),
		LagHours:         m.LagHours,
		ResidualSDKWhDay: nullFloatPtr(m.ResidualSdKwhDay),
		R2:               nullFloatPtr(m.R2),
		CVRMSE:           nullFloatPtr(m.CvRmse),
		Days:             nullIntPtr(m.Days),
		Active:           m.Active,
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
		ID:               m.ID,
		Created:          m.Created,
		Kind:             m.Kind,
		FittedFrom:       m.FittedFrom,
		FittedTo:         m.FittedTo,
		BaseKW:           m.BaseKW,
		UAKWPerK:         m.UAKWPerK,
		KneeC:            m.KneeC,
		UAColdKWPerK:     m.UAColdKWPerK,
		CapacityKWhPerK:  m.CapacityKWhPerK,
		TauHours:         m.tauHours(),
		LagHours:         m.LagHours,
		ResidualSDKWhDay: m.ResidualSDKWhDay,
		R2:               m.R2,
		CVRMSE:           m.CVRMSE,
		Days:             m.Days,
		Active:           m.Active,
	}
}

// predictPowerKW computes total electric power P(t) = P_base + P_heat(t) under the 1R1C model.
func predictPowerKW(m thermalModel, tIn, tOutLag, dTinDt float64, maxHeatKW *float64) float64 {
	var uaLoss float64
	if tIn > tOutLag {
		uaLoss = m.UAKWPerK * (tIn - tOutLag)
		if m.KneeC != nil && m.UAColdKWPerK != nil && tOutLag < *m.KneeC {
			extra := *m.UAColdKWPerK - m.UAKWPerK
			if extra > 0 {
				coldSpan := min(*m.KneeC, tIn) - tOutLag
				if coldSpan > 0 {
					uaLoss += extra * coldSpan
				}
			}
		}
	}
	var capTerm float64
	if m.CapacityKWhPerK != nil && *m.CapacityKWhPerK > 0 {
		capTerm = *m.CapacityKWhPerK * dTinDt
	}
	pHeat := max(0.0, uaLoss+capTerm)
	if maxHeatKW != nil && *maxHeatKW > 0 && pHeat > *maxHeatKW {
		pHeat = *maxHeatKW
	}
	return max(0.0, m.BaseKW) + pHeat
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
	UncertaintyKWh   *float64        `json:"uncertaintyKWh"`
	PricedQuarters   int             `json:"pricedQuarters"`
	TotalQuarters    int             `json:"totalQuarters"`
	OutdoorTemp      *float64        `json:"outdoorTemp"`
	OutdoorName      string          `json:"outdoorName"`
	OutdoorAge       *int64          `json:"outdoorAge"`
	IndoorTemp       *float64        `json:"indoorTemp"`
	IndoorCount      int             `json:"indoorCount"`
	Comparison       *burnComparison `json:"comparison"`
}

type energyPeriodStats struct {
	Count          int64    `json:"count"`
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
	OK           bool                `json:"ok"`
	Insufficient bool                `json:"insufficient"`
	Message      string              `json:"message"`
	Candidate    *energyModelSummary `json:"candidate"`
	HoldoutR2    *float64            `json:"holdoutR2"`
	HoldoutRMSE  *float64            `json:"holdoutRMSE"`
	FullCVRMSE   *float64            `json:"fullCVRMSE"`
	DailyPoints  []modelDailyPoint   `json:"dailyPoints"`
	TauCheck     *tauCheck           `json:"tauCheck"`
	PeriodStats  *energyPeriodStats  `json:"periodStats"`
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
	activeDB, err := a.ActiveEnergyModel(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		if err := a.ensureSeedModel(ctx, now); err != nil {
			return energySnapshot{}, err
		}
		activeDB, err = a.ActiveEnergyModel(ctx)
	}
	if err != nil {
		return energySnapshot{}, err
	}
	model := fromDBModel(activeDB)
	modelSum := model.summary()

	// Load sensors respecting the hidden-sensor invariant.
	allSensors, err := a.list(ctx, true)
	if err != nil {
		return energySnapshot{}, err
	}
	var outdoor *sensor
	var indoor []sensor
	usesHidden := false
	for i := range allSensors {
		sn := allSensors[i]
		if !isAdmin && sn.Hidden {
			continue
		}
		switch sn.Role {
		case "outdoor":
			outdoor = &sn
			if sn.Hidden {
				usesHidden = true
			}
		case "indoor":
			indoor = append(indoor, sn)
			if sn.Hidden {
				usesHidden = true
			}
		}
	}

	// Fetch prices covering trailing 30d + today + horizon (up to now + 48h).
	todayStart, todayEnd := helsinkiDayBounds(time.Unix(now, 0))
	thirtyDaysAgo := todayStart - 31*86400
	horizonEnd := now + 48*3600
	allPrices, err := a.SpotPricesRange(ctx, db.SpotPricesRangeParams{
		Area:  cfg.Area,
		End:   thirtyDaysAgo,
		Start: horizonEnd,
	})
	if err != nil {
		return energySnapshot{}, err
	}
	var pricesUpdatedAt int64
	for _, p := range allPrices {
		if p.Fetched > pricesUpdatedAt {
			pricesUpdatedAt = p.Fetched
		}
	}

	forecastRows, err := a.ForecastRange(ctx, db.ForecastRangeParams{
		Start:   todayStart,
		Start_2: horizonEnd,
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
	priceErr := a.energy.lastPriceErr
	forecastErr := a.energy.lastForecastErr
	a.energyMu.Unlock()

	// Compute current price now (even if sensors are unconfigured or stale).
	var priceNowC *float64
	if p, ok := lookupSpotPrice(allPrices, now); ok {
		bd := computePriceBreakdown(now, p.EurMwh, cfg)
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

	if outdoor == nil || len(indoor) == 0 {
		burn.Status = "configure_sensors"
		if isAdmin {
			burn.Message = "Assign outdoor and indoor sensor roles in Settings"
		} else {
			burn.Message = "Configure visible outdoor and indoor sensors"
		}
	} else {
		burn.OutdoorName = sensorDisplayName(*outdoor)
		outdoorMACs = []string{outdoor.Mac}
		if outdoor.Latest == nil || now-outdoor.Latest.Time > settingsCfg.Stale {
			burn.Status = "stale_outdoor"
			burn.Message = "Outdoor sensor stale, no estimate"
		} else {
			outdoorTempNow = outdoor.Latest.Temperature
			ageSec := max(int64(0), now-outdoor.Latest.Time)
			burn.OutdoorTemp = floatPtr(outdoorTempNow)
			burn.OutdoorAge = int64Ptr(ageSec)

			var freshInSum float64
			var freshInCount int
			for _, sn := range indoor {
				indoorMACs = append(indoorMACs, sn.Mac)
				if sn.Latest != nil && now-sn.Latest.Time <= settingsCfg.Stale {
					freshInSum += sn.Latest.Temperature
					freshInCount++
				}
			}
			burn.IndoorCount = freshInCount
			if freshInCount == 0 {
				burn.Status = "stale_indoor"
				burn.Message = "Indoor sensor stale, no estimate"
			} else {
				indoorTempNow = freshInSum / float64(freshInCount)
				burn.IndoorTemp = floatPtr(indoorTempNow)
				sensorsReady = true
				burn.Status = "ready"
			}
		}
	}

	var tOutLagNow float64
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
			Start:   todayStart,
			Start_2: todayEnd,
		})
		if err != nil {
			return energySnapshot{}, err
		}
		var meterCovered int64
		var meterKWh, meterEur float64
		meterPriced := 0
		for _, mr := range meterToday {
			lo := max(mr.Start, todayStart)
			hi := min(mr.End, todayEnd)
			if hi > lo {
				meterCovered += hi - lo
				frac := float64(hi-lo) / float64(mr.End-mr.Start)
				kwhPart := mr.Kwh * frac
				meterKWh += kwhPart
				if p, ok := lookupSpotPrice(allPrices, lo); ok {
					bd := computePriceBreakdown(lo, p.EurMwh, cfg)
					meterEur += kwhPart * bd.AllInC / 100.0
					meterPriced++
				} else if mr.SpotC.Valid {
					tr := transferRate(lo, cfg.TransferDayC, cfg.TransferNightC)
					allIn := mr.SpotC.Float64 + cfg.MarginC + tr + cfg.TaxC
					meterEur += kwhPart * allIn / 100.0
					meterPriced++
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
		var todayKWh, todayEur float64
		pricedQ := 0
		usedForecast := false
		maxHeat := nullFloatPtr(cfg.MaxHeatKw)
		tOutLagNow = outdoorTempNow
		var dTinNow float64

		for q := todayStart; q < todayEnd; q += 900 {
			var qOut, qIn, dTin float64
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
				qIn = indoorTempNow
				dTin = 0
			}
			lagOut = ewmaStep(lagOut, qOut, 0.25, model.LagHours)
			if q == currentQuarter {
				tOutLagNow = lagOut
				dTinNow = dTin
			}
			kw := predictPowerKW(model, qIn, lagOut, dTin, maxHeat)
			kwh := kw * 0.25
			todayKWh += kwh
			if p, ok := lookupSpotPrice(allPrices, q); ok {
				bd := computePriceBreakdown(q, p.EurMwh, cfg)
				todayEur += kwh * bd.AllInC / 100.0
				pricedQ++
			}
		}

		if usedForecast {
			burn.ForecastMode = "forecast"
		}
		nowKW := predictPowerKW(model, indoorTempNow, tOutLagNow, dTinNow, maxHeat)
		burn.NowKW = floatPtr(nowKW)
		if priceNowC != nil {
			burn.NowEurPerHour = floatPtr(nowKW * (*priceNowC) / 100.0)
		}

		if meterCovered >= todayEnd-todayStart && meterCovered > 0 {
			burn.Measured = true
			burn.TodayKWh = floatPtr(meterKWh)
			if meterPriced > 0 {
				burn.TodayEur = floatPtr(meterEur)
				burn.PricedQuarters = burn.TotalQuarters
			}
		} else {
			burn.TodayKWh = floatPtr(todayKWh)
			burn.PricedQuarters = pricedQ
			if pricedQ > 0 {
				burn.TodayEur = floatPtr(todayEur)
			}
			if model.ResidualSDKWhDay != nil && *model.ResidualSDKWhDay > 0 {
				burn.UncertaintyKWh = floatPtr(1.96 * (*model.ResidualSDKWhDay))
			}
		}

		// Trailing 30-day typical day comparison (weather factor * price factor = total factor).
		comp, err := a.computeTrailingComparison(ctx, cfg, model, outdoorMACs, indoorMACs, allPrices, todayStart, *burn.TodayKWh, burn.TodayEur)
		if err != nil {
			return energySnapshot{}, err
		}
		burn.Comparison = comp
	}

	// Build timing strip slots & recommendations from now to last known price.
	var tauChk *tauCheck
	if model.CapacityKWhPerK != nil && len(outdoorMACs) > 0 && len(indoorMACs) > 0 {
		if tc, err := a.computeTauCheck(ctx, outdoorMACs, indoorMACs, now-90*86400, now, model.tauHours()); err == nil {
			tauChk = tc
		}
	}

	var forecastForTiming []db.WeatherForecast
	if cfg.ForecastSource == "fmi" {
		forecastForTiming = forecastRows
	}
	slots, timing := buildTiming(timingInput{
		Now:             now,
		Config:          cfg,
		Model:           model,
		Prices:          allPrices,
		Forecast:        forecastForTiming,
		SensorsReady:    sensorsReady,
		OutdoorTempNow:  outdoorTempNow,
		OutdoorLagNow:   tOutLagNow,
		IndoorTempNow:   indoorTempNow,
		TauCheckWarning: tauWarningText(tauChk),
	})

	return energySnapshot{
		Enabled:          true,
		PublicVisible:    cfg.PublicVisible,
		Demo:             false,
		Now:              now,
		Timezone:         "Europe/Helsinki",
		Area:             cfg.Area,
		PriceSource:      cfg.PriceSource,
		ForecastSource:   cfg.ForecastSource,
		PriceFeedError:   priceErr,
		ForecastError:    forecastErr,
		PricesUpdatedAt:  pricesUpdatedAt,
		ForecastIssuedAt: forecastIssuedAt,
		Prices:           slots,
		Burn:             burn,
		Timing:           timing,
		Model:            &modelSum,
	}, nil
}

func tauWarningText(tc *tauCheck) string {
	if tc == nil {
		return ""
	}
	return tc.Warning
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
	start30 := todayStart - 30*86400
	outH, err := a.roleTempBuckets(ctx, outdoorMACs, start30-24*3600, todayStart, 3600)
	if err != nil {
		return nil, err
	}
	inH, err := a.roleTempBuckets(ctx, indoorMACs, start30, todayStart, 3600)
	if err != nil {
		return nil, err
	}
	maxHeat := nullFloatPtr(cfg.MaxHeatKw)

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
		var sumKWh, sumEur float64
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
			kwh := predictPowerKW(model, iVal, lagOut, 0, maxHeat)
			sumKWh += kwh
			hours++
			if p, ok := lookupSpotPrice(allPrices, h); ok {
				bd := computePriceBreakdown(h, p.EurMwh, cfg)
				sumEur += kwh * bd.AllInC / 100.0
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
		if pricedHours >= hours-2 && sumKWh > 0 {
			weightedPriceNum += sumEur * 100.0
			weightedPriceDen += sumKWh
		}
	}
	if len(dayKWhs) < 3 || weightedPriceDen <= 0 {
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
	HourStart int64
	KWh       float64
	Tout      float64
	Tin       float64
	TinFirst  float64
	TinLast   float64
}

type dailySample struct {
	Day      int64
	Date     string
	KWh      float64
	MeanTout float64
	MeanTin  float64
	DeltaTin float64
	Hours    []hourlyJoin
}

type fittedModelSpec struct {
	BaseKW          float64
	UAKWPerK        float64
	KneeC           *float64
	UAColdKWPerK    *float64
	CapacityKWhPerK *float64
	LagHours        float64
}

// fitFromHourly is a pure function that aggregates joined hourly samples into UTC days,
// runs Huber-reweighted regression with lag & optional knee grid search, and validates
// on a chronological 20% holdout.
func fitFromHourly(hours []hourlyJoin) (*modelFitResult, error) {
	if len(hours) == 0 {
		return &modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Insufficient data: no overlapping meter readings and role sensor hours found.",
			DailyPoints:  []modelDailyPoint{},
		}, nil
	}
	sort.Slice(hours, func(i, j int) bool { return hours[i].HourStart < hours[j].HourStart })

	// Group into UTC days; require at least 22 matched hours per UTC day (scale to 24h if 22-23).
	byDay := make(map[int64][]hourlyJoin)
	for _, h := range hours {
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
		for _, h := range hs {
			sumKWh += h.KWh
			sumOut += h.Tout
			sumIn += h.Tin
		}
		n := float64(len(hs))
		scale := 24.0 / n
		mOut := sumOut / n
		mIn := sumIn / n
		if mOut < minTout {
			minTout = mOut
		}
		if mOut > maxTout {
			maxTout = mOut
		}
		days = append(days, dailySample{
			Day:      d,
			Date:     time.Unix(d, 0).UTC().Format("2006-01-02"),
			KWh:      sumKWh * scale,
			MeanTout: mOut,
			MeanTin:  mIn,
			DeltaTin: hs[len(hs)-1].TinLast - hs[0].TinFirst,
			Hours:    hs,
		})
	}

	toutSpan := 0.0
	if len(days) > 0 {
		toutSpan = maxTout - minTout
	}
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

	// Build continuous lagged outdoor temperature map across all hours for each candidate lag.
	lagCandidates := []float64{0, 3, 6, 12, 24}
	trainN := int(math.Floor(0.8 * float64(len(days))))
	if trainN < 16 {
		trainN = len(days) - 4
	}
	if trainN >= len(days) {
		trainN = len(days) - 1
	}

	// Check if indoor temperature varies enough to identify thermal capacity C.
	var dTinVals []float64
	for _, d := range days[:trainN] {
		dTinVals = append(dTinVals, d.DeltaTin)
	}
	canFitC := stdDev(dTinVals) >= 0.15

	buildFeatures := func(lag float64, knee *float64) ([]float64, []float64, []float64) {
		// Compute EWMA Tout across the full sorted hourly sequence.
		lagByHour := make(map[int64]float64, len(hours))
		for i, h := range hours {
			if i == 0 || lag <= 0 {
				lagByHour[h.HourStart] = h.Tout
				continue
			}
			dtH := float64(h.HourStart-hours[i-1].HourStart) / 3600.0
			if dtH <= 0 || dtH > 48 {
				lagByHour[h.HourStart] = h.Tout
			} else {
				lagByHour[h.HourStart] = ewmaStep(lagByHour[hours[i-1].HourStart], h.Tout, dtH, lag)
			}
		}
		sumDT := make([]float64, len(days))
		sumCold := make([]float64, len(days))
		dTin := make([]float64, len(days))
		for i, ds := range days {
			var dt, cold float64
			for _, h := range ds.Hours {
				toutL := lagByHour[h.HourStart]
				if h.Tin > toutL {
					dt += h.Tin - toutL
					if knee != nil && toutL < *knee {
						span := min(*knee, h.Tin) - toutL
						if span > 0 {
							cold += span
						}
					}
				}
			}
			scale := 24.0 / float64(len(ds.Hours))
			sumDT[i] = dt * scale
			sumCold[i] = cold * scale
			dTin[i] = ds.DeltaTin
		}
		return sumDT, sumCold, dTin
	}

	yAll := make([]float64, len(days))
	for i, d := range days {
		yAll[i] = d.KWh
	}

	fitCandidateSpec := func(lag float64, knee *float64, useC bool, endIdx int) (fittedModelSpec, bool) {
		sumDT, sumCold, dTin := buildFeatures(lag, knee)
		fitOnce := func(includeBase, includeC bool) (fittedModelSpec, bool) {
			rows := make([][]float64, endIdx)
			for i := 0; i < endIdx; i++ {
				var row []float64
				if includeBase {
					row = append(row, 24.0)
				}
				row = append(row, sumDT[i])
				if knee != nil {
					row = append(row, sumCold[i])
				}
				if includeC {
					row = append(row, dTin[i])
				}
				rows[i] = row
			}
			beta, ok := fitHuberIRLS(rows, yAll[:endIdx])
			if !ok {
				return fittedModelSpec{}, false
			}
			idx := 0
			base := 0.0
			if includeBase {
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
			var capC *float64
			if includeC {
				cVal := beta[idx]
				if cVal > 0.1 && cVal < 500 {
					capC = &cVal
				} else {
					return fittedModelSpec{}, false
				}
			}
			if !isFinite(base) || !isFinite(ua) || ua <= 0 {
				return fittedModelSpec{}, false
			}
			return fittedModelSpec{
				BaseKW:          base,
				UAKWPerK:        ua,
				KneeC:           knee,
				UAColdKWPerK:    uaCold,
				CapacityKWhPerK: capC,
				LagHours:        lag,
			}, true
		}

		// Try with C first (if identifiable); fall back without C if C is non-physical.
		spec, ok := fitOnce(true, useC)
		if !ok && useC {
			spec, ok = fitOnce(true, false)
		}
		if !ok {
			return fittedModelSpec{}, false
		}
		if spec.BaseKW < 0 {
			// Enforce base >= 0 by refitting without negative intercept.
			spec2, ok2 := fitOnce(false, spec.CapacityKWhPerK != nil)
			if !ok2 {
				spec2, ok2 = fitOnce(false, false)
			}
			if !ok2 {
				return fittedModelSpec{}, false
			}
			spec = spec2
		}
		return spec, true
	}

	predictDays := func(spec fittedModelSpec) []float64 {
		sumDT, sumCold, dTin := buildFeatures(spec.LagHours, spec.KneeC)
		preds := make([]float64, len(days))
		for i := range days {
			p := 24.0*spec.BaseKW + spec.UAKWPerK*sumDT[i]
			if spec.KneeC != nil && spec.UAColdKWPerK != nil {
				p += (*spec.UAColdKWPerK - spec.UAKWPerK) * sumCold[i]
			}
			if spec.CapacityKWhPerK != nil {
				p += *spec.CapacityKWhPerK * dTin[i]
			}
			preds[i] = max(0.0, p)
		}
		return preds
	}

	// Step 1: Grid-search lag without knee using chronological holdout RMSE.
	bestLinearRMSE := math.Inf(1)
	var bestLinearSpec fittedModelSpec
	foundLinear := false
	for _, lag := range lagCandidates {
		spec, ok := fitCandidateSpec(lag, nil, canFitC, trainN)
		if !ok {
			continue
		}
		preds := predictDays(spec)
		rmse := rmseSlice(yAll[trainN:], preds[trainN:])
		if rmse < bestLinearRMSE {
			bestLinearRMSE = rmse
			bestLinearSpec = spec
			foundLinear = true
		}
	}
	if !foundLinear {
		return &modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Insufficient data: regression did not yield positive UA and non-negative base load.",
			DailyPoints:  []modelDailyPoint{},
		}, nil
	}

	// Step 2: Optional cold knee grid search around -15 °C, accepted only if holdout RMSE improves > 5%.
	bestSpec := bestLinearSpec
	bestHoldoutRMSE := bestLinearRMSE
	kneeCandidates := []float64{-12, -15, -18}
	for _, k := range kneeCandidates {
		coldTrain := 0
		for _, d := range days[:trainN] {
			if d.MeanTout < k {
				coldTrain++
			}
		}
		if coldTrain < 5 {
			continue
		}
		kVal := k
		spec, ok := fitCandidateSpec(bestLinearSpec.LagHours, &kVal, canFitC, trainN)
		if !ok {
			continue
		}
		preds := predictDays(spec)
		rmse := rmseSlice(yAll[trainN:], preds[trainN:])
		if rmse < 0.95*bestLinearRMSE && rmse < bestHoldoutRMSE {
			bestHoldoutRMSE = rmse
			bestSpec = spec
		}
	}

	// Holdout metrics computed strictly on chronological holdout (trained on trainN only).
	holdoutPreds := predictDays(bestSpec)
	holdoutY := yAll[trainN:]
	holdoutP := holdoutPreds[trainN:]
	holdoutRMSE := rmseSlice(holdoutY, holdoutP)
	holdoutMean := meanSlice(holdoutY)
	cvRMSE := 0.0
	if holdoutMean > 0 {
		cvRMSE = (holdoutRMSE / holdoutMean) * 100.0
	}
	holdoutR2 := r2Slice(holdoutY, holdoutP)

	// Refit winning specification on all days for final deployed coefficients & residuals.
	finalSpec, ok := fitCandidateSpec(bestSpec.LagHours, bestSpec.KneeC, bestSpec.CapacityKWhPerK != nil, len(days))
	if !ok {
		finalSpec = bestSpec
	}
	allPreds := predictDays(finalSpec)
	fullR2 := r2Slice(yAll, allPreds)
	fullRMSE := rmseSlice(yAll, allPreds)
	fullMean := meanSlice(yAll)
	fullCVRMSE := 0.0
	if fullMean > 0 {
		fullCVRMSE = (fullRMSE / fullMean) * 100.0
	}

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
			Holdout:      i >= trainN,
		}
	}

	fittedFrom := days[0].Day
	fittedTo := days[len(days)-1].Day + 86400
	dayCount := int64(len(days))
	tm := thermalModel{
		Kind:             "fit",
		FittedFrom:       &fittedFrom,
		FittedTo:         &fittedTo,
		BaseKW:           finalSpec.BaseKW,
		UAKWPerK:         finalSpec.UAKWPerK,
		KneeC:            finalSpec.KneeC,
		UAColdKWPerK:     finalSpec.UAColdKWPerK,
		CapacityKWhPerK:  finalSpec.CapacityKWhPerK,
		LagHours:         finalSpec.LagHours,
		ResidualSDKWhDay: &resSD,
		R2:               &fullR2,
		CVRMSE:           &cvRMSE,
		Days:             &dayCount,
		Active:           false,
	}
	sum := tm.summary()
	return &modelFitResult{
		OK:           true,
		Insufficient: false,
		Message:      fmt.Sprintf("Fitted on %d days (R² = %.3f, holdout CV(RMSE) = %.1f%%).", len(days), fullR2, cvRMSE),
		Candidate:    &sum,
		HoldoutR2:    &holdoutR2,
		HoldoutRMSE:  &holdoutRMSE,
		FullCVRMSE:   &fullCVRMSE,
		DailyPoints:  dailyPts,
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
	var beta []float64
	for iter := 0; iter < 20; iter++ {
		next, ok := solveWeightedOLS(X, y, w, p)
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
		absRes := make([]float64, n)
		for i := 0; i < n; i++ {
			var pred float64
			for j := 0; j < p; j++ {
				pred += X[i][j] * beta[j]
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

func solveWeightedOLS(X [][]float64, y, w []float64, p int) ([]float64, bool) {
	A := make([][]float64, p)
	for i := range A {
		A[i] = make([]float64, p+1)
	}
	for i := range y {
		wi := w[i]
		xi := X[i]
		yi := y[i]
		for r := 0; r < p; r++ {
			wXr := wi * xi[r]
			for c := r; c < p; c++ {
				A[r][c] += wXr * xi[c]
			}
			A[r][p] += wXr * yi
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

func (a *app) roleMACs(ctx context.Context) (outdoor []string, indoor []string, err error) {
	sensors, err := a.Sensors(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range sensors {
		switch s.Role {
		case "outdoor":
			outdoor = append(outdoor, s.Mac)
		case "indoor":
			indoor = append(indoor, s.Mac)
		}
	}
	return outdoor, indoor, nil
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
			// Find samples inside [h, hEnd).
			j := idx
			for j < len(pts) && pts[j].t < hEnd {
				j++
			}
			if j == idx {
				// No samples directly inside [h, hEnd). Check if tightly bracketed within maxGap.
				if idx > 0 && idx < len(pts) && pts[idx].t-pts[idx-1].t <= maxGap {
					a := acc[h]
					if a == nil {
						a = &accum{}
						acc[h] = a
					}
					v := 0.5 * (pts[idx-1].v + pts[idx].v)
					a.sumMean += v
					a.sumFirst += v
					a.sumLast += v
					a.count++
					a.maxCov = 1.0
				}
				continue
			}
			// Calculate uncovered duration within [h, hEnd).
			var uncovered int64
			// Leading edge: h to pts[idx].t
			prevT := int64(-1)
			if idx > 0 {
				prevT = pts[idx-1].t
			}
			if prevT < 0 || pts[idx].t-prevT > maxGap {
				uncovered += max(int64(0), pts[idx].t-h-maxGap/2)
			}
			// Internal gaps
			var sumV float64
			for k := idx; k < j; k++ {
				sumV += pts[k].v
				if k > idx {
					gap := pts[k].t - pts[k-1].t
					if gap > maxGap {
						uncovered += gap - maxGap
					}
				}
			}
			// Trailing edge: pts[j-1].t to hEnd
			nextT := int64(-1)
			if j < len(pts) {
				nextT = pts[j].t
			}
			if nextT < 0 || nextT-pts[j-1].t > maxGap {
				uncovered += max(int64(0), hEnd-pts[j-1].t-maxGap/2)
			}
			cov := max(0.0, 1.0-float64(uncovered)/3600.0)
			if cov < 0.75 {
				continue
			}
			a := acc[h]
			if a == nil {
				a = &accum{}
				acc[h] = a
			}
			a.sumMean += sumV / float64(j-idx)
			a.sumFirst += pts[idx].v
			a.sumLast += pts[j-1].v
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

func (a *app) joinedMeterHours(ctx context.Context) ([]hourlyJoin, []string, []string, error) {
	outdoorMACs, indoorMACs, err := a.roleMACs(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(outdoorMACs) == 0 || len(indoorMACs) == 0 {
		return nil, outdoorMACs, indoorMACs, nil
	}
	meters, err := a.AllMeterReadings(ctx)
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
	maxGap := max(settingsCfg.Stale, int64(900))
	if settingsCfg.RecordOnChange && settingsCfg.MaxIntervalSeconds > maxGap {
		maxGap = min(settingsCfg.MaxIntervalSeconds, int64(1800))
	}
	outHours, err := a.hourlyCoveredTemps(ctx, outdoorMACs, minH, maxH, maxGap)
	if err != nil {
		return nil, outdoorMACs, indoorMACs, err
	}
	inHours, err := a.hourlyCoveredTemps(ctx, indoorMACs, minH, maxH, maxGap)
	if err != nil {
		return nil, outdoorMACs, indoorMACs, err
	}
	joined := make([]hourlyJoin, 0, len(meterByHour))
	for h, hm := range meterByHour {
		if hm.covered < 2700 { // require >= 75% of hour in meter data
			continue
		}
		o, okO := outHours[h]
		in, okI := inHours[h]
		if !okO || !okI {
			continue
		}
		kwh := hm.kwh
		if hm.covered != 3600 {
			kwh = hm.kwh * (3600.0 / float64(hm.covered))
		}
		joined = append(joined, hourlyJoin{
			HourStart: h,
			KWh:       kwh,
			Tout:      o.mean,
			Tin:       in.mean,
			TinFirst:  in.first,
			TinLast:   in.last,
		})
	}
	sort.Slice(joined, func(i, j int) bool { return joined[i].HourStart < joined[j].HourStart })
	return joined, outdoorMACs, indoorMACs, nil
}

// detectCooldownTau detects monotonic indoor cool-down episodes (>= 3h) under steady outdoor
// temperatures and fits ln(T_in - T_out) vs time to cross-check τ = C/UA without meter data.
func detectCooldownTau(times []int64, tIn, tOut []float64, modelTau *float64) *tauCheck {
	res := &tauCheck{ModelTauHours: modelTau}
	n := len(times)
	if n < 7 || len(tIn) != n || len(tOut) != n {
		return res
	}
	var taus []float64
	i := 0
	for i < n-6 {
		// Try growing a monotonic cooling run starting at i.
		j := i
		minOut, maxOut := tOut[i], tOut[i]
		for j+1 < n {
			dt := times[j+1] - times[j]
			if dt <= 0 || dt > 3600 {
				break
			}
			// Allow tiny 0.02 °C quantization jitter but require falling trend.
			if tIn[j+1] > tIn[j]+0.02 {
				break
			}
			nMin := min(minOut, tOut[j+1])
			nMax := max(maxOut, tOut[j+1])
			if nMax-nMin > 2.0 {
				break
			}
			if tIn[j+1]-tOut[j+1] < 2.0 {
				break
			}
			minOut, maxOut = nMin, nMax
			j++
		}
		spanHours := float64(times[j]-times[i]) / 3600.0
		drop := tIn[i] - tIn[j]
		if spanHours >= 3.0 && drop >= 0.5 && tIn[i]-tOut[i] >= 2.0 {
			outMean := meanSlice(tOut[i : j+1])
			var xs, ys []float64
			valid := true
			for k := i; k <= j; k++ {
				diff := tIn[k] - outMean
				if diff <= 1.0 {
					valid = false
					break
				}
				xs = append(xs, float64(times[k]-times[i])/3600.0)
				ys = append(ys, math.Log(diff))
			}
			if valid && len(xs) >= 4 {
				slope, r2 := simpleOLS(xs, ys)
				if slope < -1e-4 && r2 >= 0.70 {
					tau := -1.0 / slope
					if tau >= 1.0 && tau <= 500.0 {
						taus = append(taus, tau)
					}
				}
			}
			i = j + 1
		} else {
			i++
		}
	}
	res.Episodes = len(taus)
	if len(taus) > 0 {
		emp := medianFloat(taus)
		res.EmpiricalTauHours = &emp
		if modelTau != nil && *modelTau > 0 {
			pct := math.Abs(emp-*modelTau) / *modelTau * 100.0
			res.DisagreementPct = &pct
			if pct > 40.0 {
				res.Warning = fmt.Sprintf(
					"Cool-down episodes suggest τ ≈ %.1f h vs model %.1f h (%.0f%% difference); verify coasting estimates.",
					emp, *modelTau, pct,
				)
			}
		}
	}
	return res
}

func simpleOLS(xs, ys []float64) (slope, r2 float64) {
	n := len(xs)
	if n < 2 {
		return 0, 0
	}
	mx, my := meanSlice(xs), meanSlice(ys)
	var num, den, tot float64
	for i := range xs {
		dx := xs[i] - mx
		dy := ys[i] - my
		num += dx * dy
		den += dx * dx
		tot += dy * dy
	}
	if den <= 1e-12 || tot <= 1e-12 {
		return 0, 0
	}
	slope = num / den
	intercept := my - slope*mx
	var ssRes float64
	for i := range xs {
		e := ys[i] - (intercept + slope*xs[i])
		ssRes += e * e
	}
	return slope, 1.0 - ssRes/tot
}

func (a *app) computeTauCheck(ctx context.Context, outdoorMACs, indoorMACs []string, from, to int64, modelTau *float64) (*tauCheck, error) {
	outB, err := a.roleTempBuckets(ctx, outdoorMACs, from, to, 1800)
	if err != nil {
		return nil, err
	}
	inB, err := a.roleTempBuckets(ctx, indoorMACs, from, to, 1800)
	if err != nil {
		return nil, err
	}
	var ts []int64
	for t := range inB {
		if _, ok := outB[t]; ok {
			ts = append(ts, t)
		}
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	inVals := make([]float64, len(ts))
	outVals := make([]float64, len(ts))
	for i, t := range ts {
		inVals[i] = inB[t]
		outVals[i] = outB[t]
	}
	return detectCooldownTau(ts, inVals, outVals, modelTau), nil
}

// computePeriodStats computes total kWh, kWh/HDD, and spot capture ratio for all imported meter data.
func (a *app) computePeriodStats(ctx context.Context, cfg db.EnergyConfig) (energyPeriodStats, error) {
	mStats, err := a.MeterReadingsStats(ctx)
	if err != nil {
		return energyPeriodStats{}, err
	}
	res := energyPeriodStats{
		Count:    mStats.Count,
		First:    mStats.FirstTs,
		Last:     mStats.LastTs,
		TotalKWh: mStats.TotalKwh,
	}
	if mStats.Count == 0 {
		return res, nil
	}
	meters, err := a.AllMeterReadings(ctx)
	if err != nil {
		return res, err
	}
	prices, err := a.SpotPricesRange(ctx, db.SpotPricesRangeParams{
		Area:  cfg.Area,
		End:   mStats.FirstTs,
		Start: mStats.LastTs,
	})
	if err != nil {
		return res, err
	}

	var wNum, wDen, avgSum float64
	var avgN int
	for _, mr := range meters {
		var spotC float64
		hasPrice := false
		if p, ok := lookupSpotPrice(prices, mr.Start); ok {
			spotC = spotInclVAT(p.EurMwh, cfg.VatPercent)
			hasPrice = true
		} else if mr.SpotC.Valid {
			spotC = mr.SpotC.Float64
			hasPrice = true
		}
		if hasPrice {
			wNum += mr.Kwh * spotC
			wDen += mr.Kwh
			avgSum += spotC
			avgN++
		}
	}
	if avgN > 0 && wDen > 0 {
		wAvg := wNum / wDen
		mAvg := avgSum / float64(avgN)
		res.WeightedSpotC = floatPtr(wAvg)
		res.MarketAvgSpotC = floatPtr(mAvg)
		if mAvg > 0.01 {
			res.CaptureRatio = floatPtr(wAvg / mAvg)
		}
	}

	// kWh per heating degree day using outdoor sensor readings (base = mean indoor or 17 °C S17).
	outdoorMACs, indoorMACs, err := a.roleMACs(ctx)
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
	hours, outdoorMACs, indoorMACs, err := a.joinedMeterHours(ctx)
	if err != nil || len(hours) == 0 {
		return nil, err
	}
	tm := fromDBModel(m)
	sum := tm.summary()

	// Build daily points & residuals for the saved model.
	lagByHour := make(map[int64]float64, len(hours))
	for i, h := range hours {
		if i == 0 || tm.LagHours <= 0 {
			lagByHour[h.HourStart] = h.Tout
			continue
		}
		dtH := float64(h.HourStart-hours[i-1].HourStart) / 3600.0
		if dtH <= 0 || dtH > 48 {
			lagByHour[h.HourStart] = h.Tout
		} else {
			lagByHour[h.HourStart] = ewmaStep(lagByHour[hours[i-1].HourStart], h.Tout, dtH, tm.LagHours)
		}
	}
	byDay := make(map[int64][]hourlyJoin)
	for _, h := range hours {
		d := (h.HourStart / 86400) * 86400
		byDay[d] = append(byDay[d], h)
	}
	dayKeys := make([]int64, 0, len(byDay))
	for d, hs := range byDay {
		if len(hs) >= 22 {
			dayKeys = append(dayKeys, d)
		}
	}
	sort.Slice(dayKeys, func(i, j int) bool { return dayKeys[i] < dayKeys[j] })
	trainN := int(math.Floor(0.8 * float64(len(dayKeys))))

	resSD := 0.0
	if tm.ResidualSDKWhDay != nil {
		resSD = *tm.ResidualSDKWhDay
	}
	pts := make([]modelDailyPoint, 0, len(dayKeys))
	for idx, d := range dayKeys {
		hs := byDay[d]
		sort.Slice(hs, func(i, j int) bool { return hs[i].HourStart < hs[j].HourStart })
		var actual, pred, sumOut, sumIn float64
		for _, h := range hs {
			actual += h.KWh
			sumOut += h.Tout
			sumIn += h.Tin
			pred += predictPowerKW(tm, h.Tin, lagByHour[h.HourStart], 0, nil)
		}
		scale := 24.0 / float64(len(hs))
		actual *= scale
		pred *= scale
		if tm.CapacityKWhPerK != nil {
			pred = max(0.0, pred+*tm.CapacityKWhPerK*(hs[len(hs)-1].TinLast-hs[0].TinFirst))
		}
		res := actual - pred
		z := 0.0
		if resSD > 0 {
			z = res / resSD
		}
		pts = append(pts, modelDailyPoint{
			Day:          d,
			Date:         time.Unix(d, 0).UTC().Format("2006-01-02"),
			ActualKWh:    actual,
			PredictedKWh: pred,
			ResidualKWh:  res,
			ZScore:       z,
			Flagged:      math.Abs(z) > 3.0,
			MeanTout:     sumOut / float64(len(hs)),
			MeanTin:      sumIn / float64(len(hs)),
			Holdout:      idx >= trainN,
		})
	}
	var tauChk *tauCheck
	if len(dayKeys) > 0 {
		if tc, err := a.computeTauCheck(ctx, outdoorMACs, indoorMACs, dayKeys[0], dayKeys[len(dayKeys)-1]+86400, tm.tauHours()); err == nil {
			tauChk = tc
		}
	}
	pStats, _ := a.computePeriodStats(ctx, cfg)
	return &modelFitResult{
		OK:          true,
		Message:     fmt.Sprintf("Active model evaluated across %d days.", len(pts)),
		Candidate:   &sum,
		DailyPoints: pts,
		TauCheck:    tauChk,
		PeriodStats: &pStats,
	}, nil
}

// adminEnergyFitHandler handles POST /api/admin/energy/fit.
// Fits a candidate model and saves it inactive; models are never switched automatically.
func (a *app) adminEnergyFitHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	cfg, err := a.EnergyConfig(ctx)
	if err != nil {
		return err
	}
	hours, outdoorMACs, indoorMACs, err := a.joinedMeterHours(ctx)
	if err != nil {
		return err
	}
	if len(outdoorMACs) == 0 || len(indoorMACs) == 0 {
		return respond(w, modelFitResult{
			OK:           false,
			Insufficient: true,
			Message:      "Assign one outdoor sensor and at least one indoor sensor in Settings before fitting.",
			DailyPoints:  []modelDailyPoint{},
		})
	}
	result, err := fitFromHourly(hours)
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
	id, err := a.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
		Created:          a.now().Unix(),
		Kind:             "fit",
		FittedFrom:       ptrNullInt(cand.FittedFrom),
		FittedTo:         ptrNullInt(cand.FittedTo),
		BaseKw:           cand.BaseKW,
		UaKwPerK:         cand.UAKWPerK,
		KneeC:            ptrNullFloat(cand.KneeC),
		UaColdKwPerK:     ptrNullFloat(cand.UAColdKWPerK),
		CapacityKwhPerK:  ptrNullFloat(cand.CapacityKWhPerK),
		LagHours:         cand.LagHours,
		ResidualSdKwhDay: ptrNullFloat(cand.ResidualSDKWhDay),
		R2:               ptrNullFloat(cand.R2),
		CvRmse:           ptrNullFloat(cand.CVRMSE),
		Days:             ptrNullInt(cand.Days),
		Active:           false,
	})
	if err != nil {
		return err
	}
	cand.ID = id
	cand.Created = a.now().Unix()
	if cand.FittedFrom != nil && cand.FittedTo != nil {
		if tc, err := a.computeTauCheck(ctx, outdoorMACs, indoorMACs, *cand.FittedFrom, *cand.FittedTo, cand.TauHours); err == nil {
			result.TauCheck = tc
		}
	}
	return respond(w, result)
}
