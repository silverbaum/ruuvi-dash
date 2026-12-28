package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const cookieName = "__Host-ruuvidash-admin"
const lifetime = 90 * 24 * time.Hour

var unauthorized = problem{401, "Sign in again or check your password"}
var wrongPassword = problem{401, "Incorrect password. Check it and try again."}

func newApp(s *store, password string) (*app, error) {
	cfg, err := s.Settings(context.Background())
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(password) == "" {
		password = ""
	}
	secret := cfg.Secret
	if val := os.Getenv("RUUVIDASH_SECRET_KEY"); val != "" {
		secret = []byte(val)
	}
	auth := os.Getenv("RUUVIDASH_GATEWAY_AUTHORIZATION")
	if strings.TrimSpace(auth) != auth || strings.ContainsAny(auth, "\r\n") {
		return nil, errors.New("invalid RUUVIDASH_GATEWAY_AUTHORIZATION header value")
	}
	var proxy, bridge netip.Addr
	for name, target := range map[string]*netip.Addr{"RUUVIDASH_TRUSTED_PROXY": &proxy, "RUUVIDASH_LOCAL_BRIDGE": &bridge} {
		if value := os.Getenv(name); value != "" {
			addr, err := netip.ParseAddr(value)
			if err != nil || addr.IsUnspecified() {
				return nil, errors.New("invalid IP address for " + name)
			}
			*target = addr.Unmap()
		}
	}
	return &app{
		proxy: proxy, localBridge: bridge,
		gatewayAuthorization: auth,
		store:                s, password: password, key: mac(secret, password),
		apiKey:         strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		endpoint:       "https://api.openai.com/v1/responses",
		client:         &http.Client{Timeout: 11 * time.Minute, CheckRedirect: rejectRedirect},
		energyClient:   &http.Client{Timeout: 15 * time.Second, CheckRedirect: feedRedirect},
		eleringURL:     env("RUUVIDASH_ELERING_URL", defaultEleringURL),
		porssisahkoURL: env("RUUVIDASH_PORSSISAHKO_URL", defaultPorssisahkoURL),
		fmiURL:         env("RUUVIDASH_FMI_URL", defaultFMIURL),
		nowFn:          time.Now,
		energyWake:     make(chan struct{}, 1),
		allowBackfill:  true,
		changed:        make(chan struct{}), done: make(chan struct{}), analysisLock: make(chan struct{}, 1),
	}, nil
}

func mac(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

func (a *app) sign(s string) string { return hex.EncodeToString(mac(a.key, s)) }

func (a *app) passwordOK(s string) bool {
	return a.password != "" && hmac.Equal([]byte(s), []byte(a.password))
}

func (a *app) signedNonce(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil || a.password == "" || !a.secureRequest(r) {
		return ""
	}
	id, signature, _ := strings.Cut(c.Value, ".")
	exp, nonce, _ := strings.Cut(id, "-")
	until, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || until <= a.now().Unix() || !hmac.Equal([]byte(signature), []byte(a.sign(id))) {
		return ""
	}
	return nonce
}

func (a *app) session(r *http.Request) string {
	nonce := a.signedNonce(r)
	if nonce == "" {
		return ""
	}
	expires, err := a.SessionExpiry(r.Context(), a.sign("session:"+nonce))
	if err != nil || expires <= a.now().Unix() {
		return ""
	}
	return a.sign("csrf:" + nonce)
}

func (a *app) issueCookie(w http.ResponseWriter, nonce string, expiry int64) {
	id := strconv.FormatInt(expiry, 10) + "-" + nonce
	setCookie(w, id+"."+a.sign(id), int(lifetime.Seconds()))
}

func (a *app) renew(w http.ResponseWriter, r *http.Request) error {
	nonce := a.signedNonce(r)
	if nonce == "" {
		return unauthorized
	}
	now := a.now()
	expiry := now.Add(lifetime).Unix()
	n, err := a.RenewSession(r.Context(), db.RenewSessionParams{TokenHash: a.sign("session:" + nonce), Now: now.Unix(), Expiry: expiry})
	if err != nil {
		return err
	}
	if n == 0 {
		return unauthorized
	}
	a.issueCookie(w, nonce, expiry)
	return nil
}

func (a *app) validCSRF(r *http.Request) bool {
	token := a.session(r)
	return token != "" && hmac.Equal([]byte(token), []byte(r.Header.Get("X-CSRF-Token")))
}

func (a *app) protect(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if a.password == "" {
			return problem{404, "Administration disabled"}
		}
		token := a.session(r)
		if token == "" {
			return unauthorized
		}
		if r.Method != "GET" && !hmac.Equal([]byte(token), []byte(r.Header.Get("X-CSRF-Token"))) {
			return problem{403, "Invalid session token"}
		}
		return h(w, r)
	}
}

func setCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (a *app) login(w http.ResponseWriter, r *http.Request) error {
	if a.password == "" {
		return problem{404, "Sign-in is turned off. Set RUUVIDASH_PASSWORD on the server, then restart it."}
	}
	if r.Header.Get("X-Ruuvi-Login") != "1" {
		return problem{403, "The sign-in request was incomplete. Reload the page and try again."}
	}
	var body struct{ Password string }
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := a.checkPassword(w, r, body.Password); err != nil {
		return err
	}
	now := a.now()
	if err := a.DeleteExpiredSessions(r.Context(), now.Unix()); err != nil {
		return err
	}
	nonce := rand.Text()
	expiry := now.Add(lifetime).Unix()
	if err := a.CreateSession(r.Context(), db.CreateSessionParams{TokenHash: a.sign("session:" + nonce), Expires: expiry}); err != nil {
		return err
	}
	a.issueCookie(w, nonce, expiry)
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) error {
	if err := a.RevokeSession(r.Context(), a.sign("session:"+a.signedNonce(r))); err != nil {
		return err
	}
	setCookie(w, "", -1)
	return respond(w, map[string]bool{"ok": true})
}

type optField[T any] struct {
	Set   bool
	Valid bool
	Value T
}

func (o *optField[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Valid = false
		return nil
	}
	var v T
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	o.Valid = true
	o.Value = v
	return nil
}

func (o optField[T]) MarshalJSON() ([]byte, error) {
	if !o.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

type sensorConfig struct {
	Mac              string            `json:"mac"`
	Name             string            `json:"name"`
	Position         int64             `json:"position"`
	Hidden           bool              `json:"hidden"`
	Pinned           bool              `json:"pinned"`
	Description      optField[string]  `json:"description"`
	TempMin          optField[float64] `json:"temp_min"`
	TempMax          optField[float64] `json:"temp_max"`
	HumidityMin      optField[float64] `json:"humidity_min"`
	HumidityMax      optField[float64] `json:"humidity_max"`
	MovementExpected optField[bool]    `json:"movement_expected"`
}

func toSensorConfig(s db.Sensor) sensorConfig {
	return sensorConfig{
		Mac:              s.Mac,
		Name:             s.Name,
		Position:         s.Position,
		Hidden:           s.Hidden,
		Pinned:           s.Pinned,
		Description:      optField[string]{Set: true, Valid: true, Value: s.Description},
		TempMin:          optField[float64]{Set: true, Valid: s.TempMin.Valid, Value: s.TempMin.Float64},
		TempMax:          optField[float64]{Set: true, Valid: s.TempMax.Valid, Value: s.TempMax.Float64},
		HumidityMin:      optField[float64]{Set: true, Valid: s.HumidityMin.Valid, Value: s.HumidityMin.Float64},
		HumidityMax:      optField[float64]{Set: true, Valid: s.HumidityMax.Valid, Value: s.HumidityMax.Float64},
		MovementExpected: optField[bool]{Set: true, Valid: s.MovementExpected.Valid, Value: s.MovementExpected.Bool},
	}
}

type settings struct {
	db.ConfigureParams
	Gateways []string `json:"gateways"`
	// Names and site notes by gateway address. Missing addresses keep their value.
	GatewayNames map[string]string `json:"gateway_names"`
	GatewaySites map[string]string `json:"gateway_sites"`
	Sensors      []sensorConfig    `json:"sensors"`
}

type gatewayStatus struct {
	ID                int64  `json:"id"`
	Mac               string `json:"mac"`
	Name              string `json:"name"`
	Site              string `json:"site"`
	LastPost          int64  `json:"lastPost"`
	LastAuthorization *bool  `json:"lastAuthorization"`
	HasEnergyData     bool   `json:"hasEnergyData"`
}

type resolvedGateway struct {
	id   int64
	mac  string
	site string
	ok   bool
}

func (a *app) resolveGateway(ctx context.Context, r *http.Request, isAdmin bool) (resolvedGateway, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("gateway"))
	if raw == "" {
		return a.resolveGatewayID(ctx, nil, isAdmin)
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		if isAdmin {
			return resolvedGateway{}, problem{400, "Unknown gateway"}
		}
		return resolvedGateway{ok: false}, nil
	}
	return a.resolveGatewayID(ctx, &id, isAdmin)
}

func (a *app) resolveGatewayID(ctx context.Context, id *int64, isAdmin bool) (resolvedGateway, error) {
	if id != nil && *id <= 0 {
		if isAdmin {
			return resolvedGateway{}, problem{400, "Unknown gateway"}
		}
		return resolvedGateway{}, nil
	}
	var g db.Gateway
	var err error
	switch {
	case !isAdmin:
		var requested int64
		if id != nil {
			requested = *id
		}
		g, err = a.PublicGateway(ctx, requested)
	case id != nil:
		g, err = a.GatewayByID(ctx, *id)
	default:
		gateways, err := a.Gateways(ctx)
		if err != nil {
			return resolvedGateway{}, err
		}
		if len(gateways) == 0 {
			return resolvedGateway{ok: true}, nil
		}
		g = gateways[0]
	}
	if errors.Is(err, sql.ErrNoRows) {
		if isAdmin {
			return resolvedGateway{}, problem{400, "Unknown gateway"}
		}
		return resolvedGateway{}, nil
	}
	if err != nil {
		return resolvedGateway{}, err
	}
	return resolvedGateway{id: g.ID, mac: g.Mac, site: g.Site, ok: true}, nil
}

// Check the persisted ID inside the write transaction, after parsing an
// upload or fitting a model. A re-paired address belongs to a new site.
func (gw resolvedGateway) requireCurrent(ctx context.Context, q *db.Queries) error {
	changed := problem{409, "Gateway changed. Reload settings and try again."}
	if gw.id == 0 {
		gateways, err := q.Gateways(ctx)
		if len(gateways) != 0 {
			return changed
		}
		return err
	}
	g, err := q.GatewayByID(ctx, gw.id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && g.Mac != gw.mac) {
		return changed
	}
	return err
}

func editableConfig(c db.Config) db.ConfigureParams {
	return db.ConfigureParams{
		Retention: c.Retention, Stale: c.Stale,
		InactiveDays: c.InactiveDays, HideInactive: c.HideInactive,
		Site: c.Site, Model: c.Model, Effort: c.Effort,
		RecordIntervalSeconds: c.RecordIntervalSeconds, RecordOnChange: c.RecordOnChange,
		MaxIntervalSeconds: c.MaxIntervalSeconds, TemperatureChange: c.TemperatureChange,
		HumidityChange: c.HumidityChange, PressureChange: c.PressureChange, AccelerationChange: c.AccelerationChange,
		AutoSaveAnalyses: c.AutoSaveAnalyses, AnalysisRetention: c.AnalysisRetention,
	}
}

func (a *app) admin(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := a.Settings(ctx)
	if err != nil {
		return err
	}
	gateways, err := a.Gateways(ctx)
	if err != nil {
		return err
	}
	energyGws, err := a.GatewaysWithEnergyData(ctx)
	if err != nil {
		return err
	}
	hasEnergy := make(map[string]bool, len(energyGws))
	for _, mac := range energyGws {
		hasEnergy[mac] = true
	}
	sensors, err := a.Sensors(ctx)
	if err != nil {
		return err
	}
	activity, err := a.Activity(ctx)
	if err != nil {
		return err
	}
	diag, err := a.Diagnostics(ctx)
	if err != nil {
		return err
	}
	reportCount, err := a.VisibleAnalysisReportCount(ctx)
	if err != nil {
		return err
	}
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		if st, e := os.Stat(a.path + suffix); e == nil {
			size += st.Size()
		}
	}
	if err := a.renew(w, r); err != nil {
		return err
	}
	allowed := make([]string, len(gateways))
	status := make([]gatewayStatus, len(gateways))
	names := make(map[string]string, len(gateways))
	sites := make(map[string]string, len(gateways))
	for i, g := range gateways {
		allowed[i] = g.Mac
		names[g.Mac] = g.Name
		sites[g.Mac] = g.Site
		var lastAuth *bool
		if g.LastAuthorization.Valid {
			v := g.LastAuthorization.Bool
			lastAuth = &v
		}
		status[i] = gatewayStatus{
			ID:                g.ID,
			Mac:               g.Mac,
			Name:              g.Name,
			Site:              g.Site,
			LastPost:          g.LastPost,
			LastAuthorization: lastAuth,
			HasEnergyData:     hasEnergy[g.Mac],
		}
	}
	sensorConfigs := make([]sensorConfig, len(sensors))
	for i, s := range sensors {
		sensorConfigs[i] = toSensorConfig(s)
	}
	cfg := settings{
		ConfigureParams: editableConfig(c),
		Gateways:        allowed,
		GatewayNames:    names,
		GatewaySites:    sites,
		Sensors:         sensorConfigs,
	}
	return respond(w, map[string]any{
		"settings": cfg, "gateways": status, "activity": activity, "samples": diag.Samples, "oldest": diag.Oldest, "bytes": size,
		"gatewayAuthRequired": a.gatewayAuthorization != "", "reportCount": reportCount,
	})
}

func resolveNullFloat(opt optField[float64], existing sql.NullFloat64) (sql.NullFloat64, error) {
	if !opt.Set {
		return existing, nil
	}
	if !opt.Valid {
		return sql.NullFloat64{}, nil
	}
	if math.IsNaN(opt.Value) || math.IsInf(opt.Value, 0) {
		return sql.NullFloat64{}, problem{400, "Expected range bounds must be finite numbers"}
	}
	return sql.NullFloat64{Float64: opt.Value, Valid: true}, nil
}

func (a *app) configure(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	currentCfg, err := a.Settings(ctx)
	if err != nil {
		return err
	}
	var x struct {
		settings
		ExpectedGatewayIDs []int64 `json:"expected_gateway_ids"`
	}
	x.RecordIntervalSeconds = -1
	x.AutoSaveAnalyses = currentCfg.AutoSaveAnalyses
	x.HideInactive = currentCfg.HideInactive
	x.AnalysisRetention = currentCfg.AnalysisRetention
	if err := decode(r, &x); err != nil {
		return err
	}
	if x.Gateways == nil {
		return problem{400, "Gateways list is required"}
	}
	gateways, err := parseGateways(x.Gateways)
	if err != nil {
		return err
	}
	if x.RecordIntervalSeconds < 0 || x.RecordIntervalSeconds > math.MaxUint32 {
		return problem{400, "Enter a recording interval between 0 and 4294967295 seconds"}
	}
	if x.MaxIntervalSeconds < 1 || x.MaxIntervalSeconds > math.MaxUint32 {
		return problem{400, "Enter a maximum interval between 1 and 4294967295 seconds"}
	}
	if min(x.TemperatureChange, x.HumidityChange, x.PressureChange, x.AccelerationChange) < 0.000001 {
		return problem{400, "Change thresholds must be at least 0.000001"}
	}
	if x.Stale < 0 || x.Stale > 31536000 || x.Retention < 1 || x.Retention > 3650 ||
		x.AnalysisRetention < 1 || x.AnalysisRetention > 3650 ||
		len(x.Site) > 2000 || len(x.Model) > 128 || strings.TrimSpace(x.Model) == "" {
		return problem{400, "Check the settings and try again"}
	}
	if x.InactiveDays <= x.Stale/86400 || x.InactiveDays > 3650 {
		return problem{400, "Sensors must go offline before they turn inactive"}
	}
	switch x.Effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
	default:
		return problem{400, "Invalid reasoning effort"}
	}
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	existing, err := q.Gateways(ctx)
	if err != nil {
		return err
	}
	// A stale browser must not silently delete a newly paired or replaced site.
	changed := problem{409, "Gateways changed. Reload settings and try again."}
	if ids := x.ExpectedGatewayIDs; ids != nil {
		if len(ids) != len(existing) {
			return changed
		}
		for i, g := range existing {
			if ids[i] != g.ID {
				return changed
			}
		}
	}
	if len(existing) != 0 {
		x.Site = ""
	}
	if err = q.Configure(ctx, x.ConfigureParams); err != nil {
		return err
	}
	existingSet := make(map[string]bool, len(existing))
	for _, g := range existing {
		existingSet[g.Mac] = true
	}
	wanted := make(map[string]bool, len(gateways))
	for _, mac := range gateways {
		wanted[mac] = true
	}
	var removed []string
	for _, g := range existing {
		if !wanted[g.Mac] {
			removed = append(removed, g.Mac)
		}
	}
	if len(removed) > 0 && x.ExpectedGatewayIDs == nil {
		return changed
	}
	for _, mac := range removed {
		if err = q.DeleteGateway(ctx, mac); err != nil {
			return err
		}
		if err = deleteGatewayEnergy(ctx, q, mac); err != nil {
			return err
		}
	}
	now := a.now().Unix()
	hadNone := len(existing) == 0
	var adoptedMac string
	for _, mac := range gateways {
		if err = q.AddGateway(ctx, mac); err != nil {
			return err
		}
		if !existingSet[mac] {
			isFirst := hadNone && adoptedMac == ""
			if err = adoptOrEnsureGatewayEnergy(ctx, q, mac, now, isFirst); err != nil {
				return err
			}
			if isFirst {
				adoptedMac = mac
			}
		}
	}
	if len(gateways) == 0 {
		if err = q.EnsureGatewayEnergyConfig(ctx, ""); err != nil {
			return err
		}
	}
	for raw, name := range x.GatewayNames {
		mac := normalizeGateway(raw)
		if !wanted[mac] {
			continue
		}
		name = strings.TrimSpace(name)
		if utf8.RuneCountInString(name) > 80 {
			return problem{400, "Gateway name too long"}
		}
		if err = q.NameGateway(ctx, db.NameGatewayParams{Name: name, Mac: mac}); err != nil {
			return err
		}
	}
	for raw, site := range x.GatewaySites {
		mac := normalizeGateway(raw)
		if !wanted[mac] {
			continue
		}
		if mac == adoptedMac && strings.TrimSpace(site) == "" {
			continue
		}
		if len(site) > 2000 {
			return problem{400, "Check the settings and try again"}
		}
		if err = q.SetGatewaySite(ctx, db.SetGatewaySiteParams{Site: site, Mac: mac}); err != nil {
			return err
		}
	}
	picksChanged := false
	seen := make(map[string]bool)
	for i, s := range x.Sensors {
		if seen[s.Mac] {
			return problem{400, "Duplicate sensor"}
		}
		seen[s.Mac] = true
		if len(s.Name) > 160 {
			return problem{400, "Sensor name too long"}
		}
		cur, err := q.GetSensor(ctx, s.Mac)
		if errors.Is(err, sql.ErrNoRows) {
			return problem{400, "Unknown sensor"}
		}
		if err != nil {
			return err
		}
		desc := cur.Description
		if s.Description.Set {
			if s.Description.Valid {
				desc = strings.TrimSpace(s.Description.Value)
			} else {
				desc = ""
			}
		}
		if utf8.RuneCountInString(desc) > 600 {
			return problem{400, "Sensor description must be at most 600 characters"}
		}
		tempMin, err := resolveNullFloat(s.TempMin, cur.TempMin)
		if err != nil {
			return err
		}
		tempMax, err := resolveNullFloat(s.TempMax, cur.TempMax)
		if err != nil {
			return err
		}
		if tempMin.Valid && tempMax.Valid && tempMin.Float64 > tempMax.Float64 {
			return problem{400, "Minimum expected temperature cannot exceed maximum"}
		}
		humMin, err := resolveNullFloat(s.HumidityMin, cur.HumidityMin)
		if err != nil {
			return err
		}
		humMax, err := resolveNullFloat(s.HumidityMax, cur.HumidityMax)
		if err != nil {
			return err
		}
		if (humMin.Valid && (humMin.Float64 < 0 || humMin.Float64 > 100)) ||
			(humMax.Valid && (humMax.Float64 < 0 || humMax.Float64 > 100)) {
			return problem{400, "Expected humidity must be between 0 and 100%"}
		}
		if humMin.Valid && humMax.Valid && humMin.Float64 > humMax.Float64 {
			return problem{400, "Minimum expected humidity cannot exceed maximum"}
		}
		moveExp := cur.MovementExpected
		if s.MovementExpected.Set {
			moveExp = sql.NullBool{Bool: s.MovementExpected.Value, Valid: s.MovementExpected.Valid}
		}
		// A new name or a hidden sensor needs a fresh automatic pick.
		name, pick := strings.TrimSpace(s.Name), cur.Pick
		picksChanged = picksChanged || name != cur.Name || s.Hidden != cur.Hidden
		if name != cur.Name || s.Hidden {
			pick = pickUndecided
		}
		n, err := q.EditSensor(ctx, db.EditSensorParams{
			Mac: s.Mac, Name: name, Position: int64(i), Hidden: s.Hidden, Pinned: s.Pinned, Pick: pick,
			Description: desc,
			TempMin:     tempMin, TempMax: tempMax, HumidityMin: humMin, HumidityMax: humMax,
			MovementExpected: moveExp,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return problem{400, "Unknown sensor"}
		}
		if s.Hidden != cur.Hidden {
			if err = q.ClearQuarantinedSensor(ctx, s.Mac); err != nil {
				return err
			}
		}
	}
	// Settings includes the previous sensor list, including any removed sites.
	for _, mac := range removed {
		if err = q.DeleteGatewayReports(ctx, mac); err != nil {
			return err
		}
		if err = q.DeleteGatewayReadings(ctx, mac); err != nil {
			return err
		}
		if err = q.DeleteGatewaySensors(ctx, mac); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if adoptedMac != "" {
		a.adoptGatewayEnergyState(adoptedMac)
	}
	for _, mac := range removed {
		a.dropGatewayEnergyState(mac)
	}
	if picksChanged {
		a.updatePicks(ctx)
	}
	a.notify()
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) forget(w http.ResponseWriter, r *http.Request) error {
	var x struct{ Mac string }
	if err := decode(r, &x); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	n, err := q.ForgetSensor(ctx, x.Mac)
	if err != nil {
		return err
	}
	if n == 0 {
		return problem{409, "Only known sensors with no retained readings can be forgotten"}
	}
	if err := forgetChosenSensor(ctx, q, x.Mac); err != nil {
		return err
	}
	if err := q.InvalidateReportsForSensor(ctx, x.Mac); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.updatePicks(ctx)
	a.notify()
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) prune(w http.ResponseWriter, r *http.Request) error {
	var x struct {
		Before  int64
		Confirm bool
	}
	if err := decode(r, &x); err != nil {
		return err
	}
	if x.Before <= 0 || x.Before > time.Now().Unix() {
		return problem{400, "Choose a past cutoff"}
	}
	query := a.Preview
	if x.Confirm {
		query = a.Prune
	}
	n, err := query(r.Context(), x.Before)
	if err != nil {
		return err
	}
	if x.Confirm {
		a.notify()
	}
	return respond(w, map[string]int64{"count": n})
}

func (a *app) backup(w http.ResponseWriter, r *http.Request) error {
	dir, err := os.MkdirTemp("", "ruuvi-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "ruuvi.db")
	if _, err = a.ExecContext(r.Context(), "VACUUM INTO ?", path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", "attachment; filename=ruuvi-"+time.Now().UTC().Format("2006-01-02")+".db")
	if _, err = io.Copy(w, f); err != nil {
		log.Print(err)
	}
	return nil
}
