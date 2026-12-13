package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const cookieName = "__Host-ruuvidash-admin"
const lifetime = 90 * 24 * time.Hour

var unauthorized = problem{401, "Sign in again or check your password"}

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
	return &app{
		gatewayAuthorization: auth,
		store:                s, password: password, key: mac(secret, password),
		apiKey:   strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		endpoint: "https://api.openai.com/v1/responses",
		client:   &http.Client{Timeout: 50 * time.Second},
		changed:  make(chan struct{}), done: make(chan struct{}), analysisLock: make(chan struct{}, 1),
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

func (a *app) sessionID(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil || a.password == "" {
		return ""
	}
	id, signature, _ := strings.Cut(c.Value, ".")
	exp, nonce, _ := strings.Cut(id, "-")
	until, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || until <= time.Now().Unix() || !hmac.Equal([]byte(signature), []byte(a.sign(id))) {
		return ""
	}
	return nonce
}
func (a *app) session(r *http.Request) string {
	nonce := a.sessionID(r)
	if nonce == "" {
		return ""
	}
	return a.sign("csrf:" + nonce)
}
func (a *app) renew(w http.ResponseWriter, nonce string) {
	id := strconv.FormatInt(time.Now().Add(lifetime).Unix(), 10) + "-" + nonce
	setCookie(w, id+"."+a.sign(id), int(lifetime.Seconds()))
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
		if a.session(r) == "" {
			return unauthorized
		}
		if r.Method != "GET" && !a.validCSRF(r) {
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
		return problem{404, "Administration disabled"}
	}
	if r.Header.Get("X-Ruuvi-Login") != "1" {
		return problem{403, "Missing login header"}
	}
	var body struct{ Password string }
	if err := decode(r, &body); err != nil {
		return err
	}
	if !a.passwordOK(body.Password) {
		return unauthorized
	}
	a.renew(w, rand.Text())
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) logout(w http.ResponseWriter, _ *http.Request) error {
	setCookie(w, "", -1)
	return respond(w, map[string]bool{"ok": true})
}

type settings struct {
	db.ConfigureParams
	Gateways []string    `json:"gateways"`
	Sensors  []db.Sensor `json:"sensors"`
}

type gatewayStatus struct {
	Mac               string `json:"mac"`
	LastPost          int64  `json:"lastPost"`
	LastAuthorization *bool  `json:"lastAuthorization"`
}

func editableConfig(c db.Config) db.ConfigureParams {
	return db.ConfigureParams{
		Retention: c.Retention, Stale: c.Stale,
		InactiveHours: c.InactiveHours, ArchiveDays: c.ArchiveDays,
		Site: c.Site, Model: c.Model, Effort: c.Effort,
		RecordIntervalSeconds: c.RecordIntervalSeconds, RecordOnChange: c.RecordOnChange,
		MaxIntervalSeconds: c.MaxIntervalSeconds, TemperatureChange: c.TemperatureChange,
		HumidityChange: c.HumidityChange, PressureChange: c.PressureChange, AccelerationChange: c.AccelerationChange,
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
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		if st, e := os.Stat(a.path + suffix); e == nil {
			size += st.Size()
		}
	}
	a.renew(w, a.sessionID(r))
	allowed := make([]string, len(gateways))
	status := make([]gatewayStatus, len(gateways))
	for i, g := range gateways {
		allowed[i] = g.Mac
		var lastAuth *bool
		if g.LastAuthorization.Valid {
			v := g.LastAuthorization.Bool
			lastAuth = &v
		}
		status[i] = gatewayStatus{Mac: g.Mac, LastPost: g.LastPost, LastAuthorization: lastAuth}
	}
	cfg := settings{editableConfig(c), allowed, sensors}
	return respond(w, map[string]any{
		"settings": cfg, "gateways": status, "activity": activity, "samples": diag.Samples, "oldest": diag.Oldest, "bytes": size,
		"gatewayAuthRequired": a.gatewayAuthorization != "",
	})
}

func (a *app) configure(w http.ResponseWriter, r *http.Request) error {
	var x settings
	x.RecordIntervalSeconds = -1
	if err := decode(r, &x); err != nil {
		return err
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
		len(x.Site) > 2000 || len(x.Model) > 128 || strings.TrimSpace(x.Model) == "" {
		return problem{400, "Check the settings and try again"}
	}
	if x.InactiveHours <= x.Stale/3600 || x.InactiveHours >= 3650*24 ||
		x.ArchiveDays <= x.InactiveHours/24 || x.ArchiveDays > 3650 {
		return problem{400, "Choose increasing intervals for offline, inactive and archived sensors"}
	}
	switch x.Effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
	default:
		return problem{400, "Invalid reasoning effort"}
	}
	ctx := r.Context()
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	if err = q.Configure(ctx, x.ConfigureParams); err != nil {
		return err
	}
	existing, err := q.Gateways(ctx)
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(gateways))
	for _, mac := range gateways {
		wanted[mac] = true
	}
	for _, g := range existing {
		if !wanted[g.Mac] {
			if err = q.DeleteGateway(ctx, g.Mac); err != nil {
				return err
			}
		}
	}
	for _, mac := range gateways {
		if err = q.AddGateway(ctx, mac); err != nil {
			return err
		}
	}
	seen := make(map[string]bool)
	for i, s := range x.Sensors {
		if seen[s.Mac] {
			return problem{400, "Duplicate sensor"}
		}
		seen[s.Mac] = true
		if len(s.Name) > 160 {
			return problem{400, "Sensor name too long"}
		}
		n, err := q.EditSensor(ctx, db.EditSensorParams{Mac: s.Mac, Name: strings.TrimSpace(s.Name), Position: int64(i), Hidden: s.Hidden, Pinned: s.Pinned})
		if err != nil {
			return err
		}
		if n != 1 {
			return problem{400, "Unknown sensor"}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.notify()
	return respond(w, map[string]bool{"ok": true})
}

func (a *app) forget(w http.ResponseWriter, r *http.Request) error {
	var x struct{ Mac string }
	if err := decode(r, &x); err != nil {
		return err
	}
	n, err := a.ForgetSensor(r.Context(), x.Mac)
	if err != nil {
		return err
	}
	if n == 0 {
		return problem{409, "Only known sensors with no retained readings can be forgotten"}
	}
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
