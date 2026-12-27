// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

type store struct {
	*sql.DB
	*db.Queries
	path         string
	accelDivisor float64
}

func openStore(path string) (*store, error) {
	divisor := 1.0
	switch strings.ToLower(env("RUUVIDASH_ACCEL_UNIT", "g")) {
	case "g":
	case "mg":
		divisor = 1000
	default:
		return nil, errors.New("RUUVIDASH_ACCEL_UNIT must be g or mg")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: abs}
	conn, err := sql.Open("sqlite", uri.String()+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(8)
	s := &store{DB: conn, Queries: db.New(conn), path: abs, accelDivisor: divisor}
	if err = s.migrate(); err != nil {
		conn.Close()
		return nil, err
	}
	return s, nil
}

func (s *store) migrate() error {
	var n int
	if err := s.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='data'").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("legacy database detected, choose a separate v2 database")
	}
	if _, err := s.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	scripts, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	if version > len(scripts) {
		return errors.New("database requires a newer Ruuvi Dash")
	}
	for i, entry := range scripts {
		if i < version {
			continue
		}
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		if _, err = tx.Exec(string(script)); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", i+1)); err != nil {
			return err
		}
	}
	if version == 0 {
		c, err := s.WithTx(tx).Settings(context.Background())
		if err != nil {
			return err
		}
		stale, err := strconv.ParseInt(env("RUUVIDASH_LIVE_STALE_SECONDS", "600"), 10, 64)
		if err != nil || stale < 0 || stale > 31536000 {
			return errors.New("invalid stale interval")
		}
		cfg := editableConfig(c)
		cfg.Stale = stale
		cfg.InactiveDays = max(c.InactiveDays, stale/86400+1)
		cfg.Site = env("RUUVIDASH_SITE_DESCRIPTION", c.Site)
		cfg.Model = env("OPENAI_MODEL", env("RUUVIDASH_AI_MODEL", c.Model))
		cfg.Effort = env("RUUVIDASH_AI_REASONING_EFFORT", c.Effort)
		err = s.WithTx(tx).Configure(context.Background(), cfg)
		if err != nil {
			return err
		}
		gateways, err := parseGatewayEnv(os.Getenv("RUUVIDASH_GATEWAY"))
		if err != nil {
			return err
		}
		now := time.Now().Unix()
		for i, mac := range gateways {
			if err = s.WithTx(tx).AddGateway(context.Background(), mac); err != nil {
				return err
			}
			if err = adoptOrEnsureGatewayEnergy(context.Background(), s.WithTx(tx), mac, now, i == 0); err != nil {
				return err
			}
			if cfg.Site != "" {
				if err = s.WithTx(tx).SetGatewaySite(context.Background(), db.SetGatewaySiteParams{Site: cfg.Site, Mac: mac}); err != nil {
					return err
				}
			}
		}
		if len(gateways) > 0 {
			if err = s.WithTx(tx).ClearConfigSite(context.Background()); err != nil {
				return err
			}
		}
	}
	if version < 7 {
		interval, err := strconv.ParseUint(env("RUUVIDASH_RECORD_INTERVAL_SECONDS", "0"), 10, 32)
		if err != nil {
			return errors.New("RUUVIDASH_RECORD_INTERVAL_SECONDS must be a non-negative whole number of seconds (0–4294967295)")
		}
		if _, err = tx.Exec("UPDATE config SET record_interval_seconds=? WHERE id=1", interval); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type finite float64

func (n *finite) UnmarshalJSON(data []byte) error {
	var raw json.Number
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	value, err := raw.Float64()
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return badPacket
	}
	*n = finite(value)
	return nil
}

type unixSecond int64

func (u *unixSecond) UnmarshalJSON(data []byte) error {
	var n finite
	if err := n.UnmarshalJSON(data); err != nil {
		return err
	}
	if n != finite(int64(n)) {
		return badPacket
	}
	*u = unixSecond(n)
	return nil
}

type tag struct {
	ID                              string
	Temperature, Humidity, Pressure *finite
	AccelX, AccelY, AccelZ          *finite
	Timestamp                       *unixSecond
}

func (s *store) axis(n *finite) sql.NullFloat64 {
	if n == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: float64(*n) / s.accelDivisor, Valid: true}
}

type packet struct {
	hasAuthorization bool
	Data             struct {
		Gateway string         `json:"gw_mac"`
		Tags    map[string]tag `json:"tags"`
	} `json:"data"`
}

const maxGateways = 64

func validID(s string) bool { return len(s) <= 128 && strings.TrimSpace(s) != "" }

func normalizeGateway(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func parseGateways(list []string) ([]string, error) {
	if len(list) > maxGateways {
		return nil, problem{400, "Too many gateways"}
	}
	seen := make(map[string]bool, len(list))
	result := make([]string, 0, len(list))
	for _, raw := range list {
		if !validID(raw) {
			return nil, problem{400, "Invalid gateway MAC"}
		}
		mac := normalizeGateway(raw)
		if seen[mac] {
			return nil, problem{400, "Duplicate gateway"}
		}
		seen[mac] = true
		result = append(result, mac)
	}
	sort.Strings(result)
	return result, nil
}

func parseGatewayEnv(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	return parseGateways(strings.Split(raw, ","))
}

// Flask always sent null axes in the pressure-normalized acknowledgement.
// The actual acceleration readings remain available through the dashboard API.
type gatewayReading struct {
	ID          string   `json:"id"`
	Temperature float64  `json:"temperature"`
	Humidity    float64  `json:"humidity"`
	Pressure    float64  `json:"pressure"`
	AccelX      *float64 `json:"accelX"`
	AccelY      *float64 `json:"accelY"`
	AccelZ      *float64 `json:"accelZ"`
}

type receipt struct {
	Status         string                    `json:"status"`
	Data           map[string]gatewayReading `json:"data"`
	inserted       int64
	adoptedGateway string
}

func adoptOrEnsureGatewayEnergy(ctx context.Context, q *db.Queries, mac string, now int64, isFirst bool) error {
	if isFirst {
		if err := q.AdoptEnergyConfig(ctx, mac); err != nil {
			return err
		}
		if err := q.AdoptWeatherForecast(ctx, mac); err != nil {
			return err
		}
		if err := q.AdoptMeterImports(ctx, mac); err != nil {
			return err
		}
		if err := q.AdoptMeterReadings(ctx, mac); err != nil {
			return err
		}
		if err := q.AdoptEnergyModels(ctx, mac); err != nil {
			return err
		}
		if cfg, err := q.Settings(ctx); err == nil && cfg.Site != "" {
			if err := q.SetGatewaySite(ctx, db.SetGatewaySiteParams{Site: cfg.Site, Mac: mac}); err != nil {
				return err
			}
			if err := q.ClearConfigSite(ctx); err != nil {
				return err
			}
		}
	}
	if err := q.EnsureGatewayEnergyConfig(ctx, mac); err != nil {
		return err
	}
	n, err := q.CountEnergyModels(ctx, mac)
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := q.InsertEnergyModel(ctx, db.InsertEnergyModelParams{
			Gateway:  mac,
			Created:  now,
			Kind:     "seed",
			BaseKw:   seedBaseKW,
			UaKwPerK: seedUAKWPerK,
			LagHours: 0,
			Active:   true,
		}); err != nil {
			return err
		}
	}
	return nil
}

func deleteGatewayEnergy(ctx context.Context, q *db.Queries, mac string) error {
	if err := q.DeleteGatewayForecast(ctx, mac); err != nil {
		return err
	}
	if err := q.DeleteGatewayMeterReadings(ctx, mac); err != nil {
		return err
	}
	if err := q.DeleteGatewayMeterImports(ctx, mac); err != nil {
		return err
	}
	if err := q.DeleteGatewayEnergyModels(ctx, mac); err != nil {
		return err
	}
	return q.DeleteGatewayEnergyConfig(ctx, mac)
}

func (s *store) ingest(ctx context.Context, p packet, now int64) (receipt, error) {
	if !validID(p.Data.Gateway) || p.Data.Tags == nil {
		return receipt{}, badPacket
	}
	g := normalizeGateway(p.Data.Gateway)
	macs := make([]string, 0, len(p.Data.Tags))
	for mac, t := range p.Data.Tags {
		if !validID(mac) || !validID(t.ID) || t.Temperature == nil || t.Humidity == nil || t.Pressure == nil {
			return receipt{}, badPacket
		}
		if t.Timestamp != nil && (int64(*t.Timestamp) < 0 || int64(*t.Timestamp) > now+300) {
			return receipt{}, badPacket
		}
		// Keep the sum of squares finite for the generated magnitude.
		for _, axis := range []*finite{t.AccelX, t.AccelY, t.AccelZ} {
			if axis != nil && math.Abs(float64(*axis)) > math.Sqrt(math.MaxFloat64/4) {
				return receipt{}, badPacket
			}
		}
		macs = append(macs, mac)
	}
	sort.Strings(macs)
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return receipt{}, err
	}
	defer tx.Rollback()
	q := s.WithTx(tx)
	existingGateways, err := q.Gateways(ctx)
	if err != nil {
		return receipt{}, err
	}
	isFirst := len(existingGateways) == 0
	count, err := q.AcceptGateway(ctx, db.AcceptGatewayParams{
		Mac: g, LastPost: now,
		LastAuthorization: sql.NullBool{Bool: p.hasAuthorization, Valid: true},
	})
	if err != nil {
		return receipt{}, err
	}
	if count == 0 {
		return receipt{}, problem{403, "Unknown gateway"}
	}
	var adoptedGateway string
	if isFirst {
		if err = adoptOrEnsureGatewayEnergy(ctx, q, g, now, true); err != nil {
			return receipt{}, err
		}
		adoptedGateway = g
	}
	policy, err := q.Recording(ctx)
	if err != nil {
		return receipt{}, err
	}
	var inserted int64
	for _, mac := range macs {
		t := p.Data.Tags[mac]
		if err = q.Register(ctx, mac); err != nil {
			return receipt{}, err
		}
		var oldGw string
		if prev, err := q.GetSensor(ctx, mac); err == nil {
			oldGw = prev.Gateway
		}
		if err = q.AssignGateway(ctx, db.AssignGatewayParams{Gateway: g, Now: now, Mac: mac}); err != nil {
			return receipt{}, err
		}
		if oldGw == "" {
			if _, err = q.ReleaseQuarantinedSensor(ctx, db.ReleaseQuarantinedSensorParams{Mac: mac, Gateway: g}); err != nil {
				return receipt{}, err
			}
		} else if oldGw != g {
			if cur, err := q.GetSensor(ctx, mac); err == nil && cur.Gateway == g {
				if err := forgetChosenSensorInGateway(ctx, q, oldGw, mac); err != nil {
					return receipt{}, err
				}
			}
		}
		row := db.RecordParams{
			Mac: mac, Measured: now, Received: now,
			TagID:       sql.NullString{String: t.ID, Valid: t.ID != mac},
			Temperature: float64(*t.Temperature), Humidity: float64(*t.Humidity), Pressure: float64(*t.Pressure) / 1000,
			AccelX: s.axis(t.AccelX), AccelY: s.axis(t.AccelY), AccelZ: s.axis(t.AccelZ),
		}
		if t.Timestamp != nil {
			row.Stamp = sql.NullInt64{Int64: int64(*t.Timestamp), Valid: true}
			row.Measured = int64(*t.Timestamp)
		}
		n, err := record(ctx, q, row, policy)
		if err != nil {
			return receipt{}, err
		}
		inserted += n
	}
	// Read the acknowledgement from the same transaction. Another gateway
	// request must not change this response between the write and the snapshot.
	rows, err := q.GatewaySnapshot(ctx)
	if err != nil {
		return receipt{}, err
	}
	data := make(map[string]gatewayReading, len(rows))
	for _, row := range rows {
		data[row.Mac] = gatewayReading{ID: row.TagID, Temperature: row.Temperature, Humidity: row.Humidity, Pressure: row.Pressure}
	}
	if err := tx.Commit(); err != nil {
		return receipt{}, err
	}
	return receipt{Status: "success", Data: data, inserted: inserted, adoptedGateway: adoptedGateway}, nil
}

func (s *store) retain(ctx context.Context, now time.Time) error {
	if _, err := s.ExecContext(ctx, "DELETE FROM readings WHERE measured < ? - 86400*(SELECT retention FROM config)", now.Unix()); err != nil {
		return err
	}
	_, err := s.ExecContext(ctx, "DELETE FROM analysis_reports WHERE created_at < ? - 86400*(SELECT analysis_retention FROM config)", now.Unix())
	return err
}

type point struct {
	Time        int64   `json:"time"`
	Temperature float64 `json:"temperature"`
	Humidity    float64 `json:"humidity"`
	Pressure    float64 `json:"pressure"`
}

func (p point) dewPoint() *float64 {
	v := p.values()[3]
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("dew_point", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		var temp, humidity sql.NullFloat64
		if err := temp.Scan(args[0]); err != nil {
			return nil, err
		}
		if err := humidity.Scan(args[1]); err != nil {
			return nil, err
		}
		d := point{Temperature: temp.Float64, Humidity: humidity.Float64}.dewPoint()
		if d == nil {
			return nil, nil
		}
		return *d, nil
	})
}

type latestReading struct {
	DewPoint *float64 `json:"dewPoint"`
	point
	AccelX       *float64 `json:"accelX"`
	AccelY       *float64 `json:"accelY"`
	AccelZ       *float64 `json:"accelZ"`
	Acceleration *float64 `json:"acceleration"`
}

type sensor struct {
	Mac      string `json:"mac"`
	Name     string `json:"name"`
	Position int64  `json:"position"`
	Hidden   bool   `json:"hidden"`
	Pinned   bool   `json:"pinned"`
	// Stable opaque ID of the gateway in the overview, 0 when unknown. The address stays
	// private because uploads are accepted from any known gateway address.
	Gateway    int64 `json:"gateway"`
	gatewayMac string
	Latest     *latestReading `json:"latest"`
}

func (s *store) list(ctx context.Context, all bool) ([]sensor, error) {
	rows, err := s.QueryContext(ctx, `SELECT s.mac,s.name,s.position,s.hidden,s.pinned,s.gateway,COALESCE(g.id,0),r.measured,r.temperature,r.humidity,r.pressure,
 r.accel_x,r.accel_y,r.accel_z,r.acceleration
 FROM sensors s LEFT JOIN gateways g ON g.mac=s.gateway
 LEFT JOIN readings r ON r.id=(SELECT id FROM readings WHERE mac=s.mac ORDER BY measured DESC,id DESC LIMIT 1)
 WHERE ? OR (NOT s.hidden AND g.id IS NOT NULL) ORDER BY s.position,s.mac`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []sensor{}
	for rows.Next() {
		var sn sensor
		var t sql.NullInt64
		var temp, h, p sql.NullFloat64
		var latest latestReading
		if err := rows.Scan(&sn.Mac, &sn.Name, &sn.Position, &sn.Hidden, &sn.Pinned, &sn.gatewayMac, &sn.Gateway, &t, &temp, &h, &p,
			&latest.AccelX, &latest.AccelY, &latest.AccelZ, &latest.Acceleration); err != nil {
			return nil, err
		}
		if t.Valid {
			latest.point = point{t.Int64, temp.Float64, h.Float64, p.Float64}
			latest.DewPoint = latest.dewPoint()
			sn.Latest = &latest
		}
		result = append(result, sn)
	}
	return result, rows.Err()
}

type bucket struct {
	point
	Mean  float64 `json:"mean"`
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	Count int64   `json:"count"`
}

func (s *store) history(ctx context.Context, start, end int64, metric string) (map[string][]bucket, error) {
	column, ok := map[string]string{
		"dewPoint": "dew_point(temperature,humidity)", "temperature": "temperature", "humidity": "humidity", "pressure": "pressure",
		"acceleration": "acceleration", "accelX": "accel_x", "accelY": "accel_y", "accelZ": "accel_z",
	}[metric]
	if !ok {
		return nil, problem{400, "Invalid metric"}
	}
	if start < 0 || end <= start || end-start > 366*86400 {
		return nil, problem{400, "Choose a range up to 366 days"}
	}
	step := (end-start)/480 + 1
	rows, err := s.QueryContext(ctx, `SELECT r.mac,MIN(measured),AVG(temperature),AVG(humidity),AVG(pressure),
 AVG(`+column+`),MIN(`+column+`),MAX(`+column+`),COUNT(*)
 FROM readings r JOIN sensors s USING(mac) WHERE measured BETWEEN ? AND ? AND NOT hidden AND s.gateway IN (SELECT mac FROM gateways) AND `+column+` IS NOT NULL
 GROUP BY r.mac,(measured-?)/? ORDER BY r.mac,MIN(measured)`, start, end, start, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]bucket{}
	for rows.Next() {
		var b bucket
		var mac string
		if err := rows.Scan(&mac, &b.Time, &b.Temperature, &b.Humidity, &b.Pressure, &b.Mean, &b.Low, &b.High, &b.Count); err != nil {
			return nil, err
		}
		result[mac] = append(result[mac], b)
	}
	return result, rows.Err()
}
