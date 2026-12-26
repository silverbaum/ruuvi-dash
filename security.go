// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

func peerIP(r *http.Request) netip.Addr {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	return peer.Addr().Unmap()
}

func (a *app) https(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	values := r.Header.Values("X-Forwarded-Proto")
	return a.proxy.IsValid() && peerIP(r) == a.proxy && len(values) == 1 && values[0] == "https"
}

func forwarded(r *http.Request) bool {
	return len(r.Header.Values("Forwarded"))+len(r.Header.Values("X-Forwarded-For"))+len(r.Header.Values("X-Forwarded-Proto")) > 0
}

func (a *app) localRequest(r *http.Request) bool {
	peer := peerIP(r)
	if forwarded(r) || !(peer.IsLoopback() || (a.localBridge.IsValid() && peer == a.localBridge)) {
		return false
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip, _ := netip.ParseAddr(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || ip.IsLoopback()
}

func (a *app) secureRequest(r *http.Request) bool {
	return a.https(r) || a.localRequest(r)
}

func (a *app) passwordRoute(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !a.secureRequest(r) {
			return problem{403, "Passwords need a secure connection. Open the dashboard over HTTPS or on localhost and try again."}
		}
		return h(w, r)
	}
}

func rejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func feedRedirect(req *http.Request, via []*http.Request) error {
	origin := via[0].URL
	if len(via) >= 5 || origin.Scheme != "https" || req.URL.Scheme != "https" || req.URL.User != nil || !strings.EqualFold(req.URL.Host, origin.Host) {
		return http.ErrUseLastResponse
	}
	return nil
}

type failureWindow struct {
	count        int
	until, reset time.Time
}

type passwordLimiter struct {
	sync.Mutex
	byPeer map[netip.Addr]failureWindow
	global failureWindow
}

func (a *app) checkPassword(w http.ResponseWriter, r *http.Request, password string) error {
	if a.password == "" || password == "" {
		return unauthorized
	}
	ip := peerIP(r)
	limiter := &a.attempts
	limiter.Lock()
	defer limiter.Unlock()
	now := a.now()
	if !now.Before(limiter.global.reset) {
		limiter.global = failureWindow{reset: now.Add(time.Minute)}
	}
	failures := limiter.byPeer[ip]
	if !now.Before(failures.reset) {
		failures = failureWindow{reset: now.Add(5 * time.Minute)}
	}
	until := failures.until
	if limiter.global.count >= 50 && limiter.global.reset.After(until) {
		until = limiter.global.reset
	}
	if now.Before(until) {
		seconds := strconv.Itoa(int((until.Sub(now) + time.Second - 1) / time.Second))
		w.Header().Set("Retry-After", seconds)
		unit := " seconds"
		if seconds == "1" {
			unit = " second"
		}
		return problem{429, "Too many sign-in attempts. Wait " + seconds + unit + ", then try again."}
	}
	if a.passwordOK(password) {
		delete(limiter.byPeer, ip)
		return nil
	}
	if limiter.byPeer == nil {
		limiter.byPeer = make(map[netip.Addr]failureWindow)
	}
	for addr, f := range limiter.byPeer {
		if !now.Before(f.reset) {
			delete(limiter.byPeer, addr)
		}
	}
	limiter.global.count++
	failures.count++
	if failures.count >= 5 {
		failures.until = now.Add(time.Second << min(failures.count-5, 6))
	}
	limiter.byPeer[ip] = failures
	log.Printf("Password verification failed for peer %s", ip)
	return wrongPassword
}
