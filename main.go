// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/hmac"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed all:web/dist
var assets embed.FS

func env(key, fallback string) string {
	if x := os.Getenv(key); x != "" {
		return x
	}
	return fallback
}

func main() {
	if _, err := assets.ReadFile("web/dist/index.html"); err != nil {
		log.Fatal("Missing embedded UI. Run just build first.")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	s, err := openStore(env("RUUVIDASH_DATABASE_PATH", "ruuvi-v2.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	a, err := newApp(s, os.Getenv("RUUVIDASH_PASSWORD"))
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: env("RUUVIDASH_ADDR", "127.0.0.1:8000"), Handler: a.routes(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second}
	server.RegisterOnShutdown(func() { close(a.done) })
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if err := s.retain(ctx, time.Now()); err != nil {
				log.Print(err)
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	go a.runEnergyPoller(ctx)
	go func() {
		log.Printf("Ruuvi Dash v2 listening on %s", server.Addr)
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	timeout, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err = server.Shutdown(timeout); err != nil {
		log.Print(err)
	}
}

type app struct {
	proxy, localBridge netip.Addr
	attempts           passwordLimiter
	*store
	password             string
	gatewayAuthorization string
	key                  []byte
	apiKey, endpoint     string
	client               *http.Client
	energyClient         *http.Client
	eleringURL           string
	porssisahkoURL       string
	fmiURL               string
	nowFn                func() time.Time
	energyWake           chan struct{}
	pickMu               sync.Mutex
	pickChecks           map[int64]pickCheck
	energyMu             sync.Mutex
	energy               energyRuntime
	allowBackfill        bool
	analysisLock         chan struct{}
	mu                   sync.Mutex
	changed, done        chan struct{}
}

type problem struct {
	code    int
	message string
}

func (p problem) Error() string { return p.message }

var badPacket = problem{400, "Invalid gateway payload"}

type handler func(http.ResponseWriter, *http.Request) error

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		var p problem
		if !errors.As(err, &p) {
			log.Printf("%s: %v", r.URL.Path, err)
			p = problem{500, "Unable to complete request"}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(p.code)
		respond(w, map[string]string{"message": p.message, "status": "error"})
	}
}

func respond(w http.ResponseWriter, data any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(data)
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	if err := dec.Decode(dst); err != nil || dec.Decode(new(any)) != io.EOF {
		return problem{400, "Invalid JSON body"}
	}
	return nil
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	origins := http.NewCrossOriginProtection()
	origins.AddInsecureBypassPattern("POST /request")
	mux.Handle("GET /healthz", handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.Settings(r.Context()); err != nil {
			return err
		}
		return respond(w, map[string]string{"status": "ok"})
	}))
	mux.Handle("POST /request", handler(a.accept))
	mux.Handle("GET /api/overview", handler(a.overview))
	mux.Handle("GET /api/history", handler(a.graph))
	mux.Handle("GET /api/explore", handler(a.graph))
	mux.HandleFunc("GET /api/events", a.events)
	mux.Handle("POST /api/login", a.passwordRoute(a.login))
	mux.Handle("POST /api/logout", a.protect(a.logout))
	mux.Handle("GET /api/admin", a.protect(a.admin))
	mux.Handle("POST /api/admin/settings", a.protect(a.configure))
	mux.Handle("POST /api/admin/forget", a.protect(a.forget))
	mux.Handle("POST /api/admin/prune", a.protect(a.prune))
	mux.Handle("GET /api/admin/backup", a.protect(a.backup))
	mux.Handle("GET /api/energy", handler(a.energyHandler))
	mux.Handle("GET /api/admin/energy", a.protect(a.adminEnergyGetHandler))
	mux.Handle("POST /api/admin/energy", a.protect(a.adminEnergyPostHandler))
	mux.Handle("POST /api/admin/energy/import", a.protect(a.adminEnergyImportHandler))
	mux.Handle("POST /api/admin/energy/fit", a.protect(a.adminEnergyFitHandler))
	mux.Handle("POST /api/admin/energy/activate", a.protect(a.adminEnergyActivateHandler))
	mux.Handle("POST /analyze", a.passwordRoute(a.analyze))
	mux.Handle("POST /api/analyze/preview", a.passwordRoute(a.analyzePreview))
	mux.Handle("POST /api/analyze/visualization", handler(a.visualizationHandler))
	mux.Handle("GET /api/analysis/reports", a.protect(a.listReportsHandler))
	mux.Handle("POST /api/analysis/reports", a.protect(a.saveReportHandler))
	mux.Handle("GET /api/analysis/reports/{id}", a.protect(a.getReportHandler))
	mux.Handle("DELETE /api/analysis/reports/{id}", a.protect(a.deleteReportHandler))
	mux.Handle("POST /api/analysis/reports/prune", a.protect(a.pruneReportsHandler))
	mux.Handle("GET /api/analysis/compare", a.protect(a.compareReportsHandler))
	mux.Handle("POST /api/analysis/compare/analyze", a.protect(a.compareAnalyzeHandler))
	root, _ := fs.Sub(assets, "web/dist")
	files := http.FileServer(http.FS(root))
	for _, path := range []string{"/{$}", "/dashboard", "/explore", "/analysis", "/settings", "/supersecretadmin"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { r.URL.Path = "/"; files.ServeHTTP(w, r) })
	}
	mux.Handle("GET /assets/", files)
	mux.Handle("GET /favicon.svg", files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		if a.https(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if origins.Check(r) != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			respond(w, map[string]string{"message": "Cross-origin request denied", "status": "error"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *app) accept(w http.ResponseWriter, r *http.Request) error {
	auth := r.Header.Values("Authorization")
	if a.gatewayAuthorization != "" && (len(auth) != 1 || !hmac.Equal([]byte(auth[0]), []byte(a.gatewayAuthorization))) {
		return problem{403, "Invalid gateway credentials"}
	}
	var body *packet
	if decode(r, &body) != nil || body == nil {
		return problem{400, "Invalid JSON payload"}
	}
	body.hasAuthorization = len(auth) == 1 && strings.TrimSpace(auth[0]) != ""
	result, err := a.ingest(r.Context(), *body, time.Now().Unix())
	if err != nil {
		return err
	}
	if result.adoptedGateway != "" {
		a.adoptGatewayEnergyState(result.adoptedGateway)
	}
	if result.inserted > 0 {
		a.notify()
	}
	return respond(w, result)
}

type overviewGateway struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (a *app) overview(w http.ResponseWriter, r *http.Request) error {
	sensors, err := a.list(r.Context(), false)
	if err != nil {
		return err
	}
	c, err := a.Settings(r.Context())
	if err != nil {
		return err
	}
	known, err := a.Gateways(r.Context())
	if err != nil {
		return err
	}
	// List only gateways with visible sensors, so hidden ones leave no trace.
	used := make(map[int64]bool)
	for _, s := range sensors {
		used[s.Gateway] = true
	}
	gateways := []overviewGateway{}
	for _, g := range known {
		if used[g.ID] {
			gateways = append(gateways, overviewGateway{ID: g.ID, Name: g.Name})
			delete(used, g.ID)
		}
	}
	// A site removed between the two reads can no longer be selected.
	sensors = slices.DeleteFunc(sensors, func(s sensor) bool { return used[s.Gateway] })
	csrf := a.session(r)
	result := map[string]any{
		"inactive_days": c.InactiveDays, "hide_inactive": c.HideInactive, "gateways": gateways,
		"sensors": sensors, "stale": c.Stale, "now": time.Now().Unix(),
		"enabled": a.password != "", "csrf": csrf, "ai": a.apiKey != "" && a.password != "",
	}
	// A site can still have saved reports after its last sensor moves.
	if csrf != "" && len(known) != len(gateways) {
		all := make([]overviewGateway, len(known))
		for i, g := range known {
			all[i] = overviewGateway{ID: g.ID, Name: g.Name}
		}
		result["configuredGateways"] = all
	}
	return respond(w, result)
}

func (a *app) graph(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	start, e1 := strconv.ParseInt(q.Get("start"), 10, 64)
	end, e2 := strconv.ParseInt(q.Get("end"), 10, 64)
	if e1 != nil || e2 != nil {
		return problem{400, "Invalid range"}
	}
	if r.URL.Path == "/api/explore" {
		data, err := a.explore(r.Context(), start, end, time.Now().Unix())
		if err != nil {
			return err
		}
		return respond(w, data)
	}
	data, err := a.history(r.Context(), start, end, q.Get("metric"))
	if err != nil {
		return err
	}
	return respond(w, data)
}

func (a *app) notify() {
	a.mu.Lock()
	defer a.mu.Unlock()
	close(a.changed)
	a.changed = make(chan struct{})
}

func (a *app) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	rc := http.NewResponseController(w)
	msg := "data: refresh"
	for {
		a.mu.Lock()
		changed := a.changed
		a.mu.Unlock()
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err := fmt.Fprintf(w, "%s\n\n", msg); err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.done:
			return
		case <-ticker.C:
			msg = ": connected"
		case <-changed:
			msg = "data: refresh"
		}
	}
}
