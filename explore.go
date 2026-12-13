// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"context"
	"database/sql"
	"math"
	"slices"
)

type observation struct {
	point
	x, y, z sql.NullFloat64
}

type frame struct {
	Time int64   `json:"time"`
	X    float64 `json:"accelX"`
	Y    float64 `json:"accelY"`
	Z    float64 `json:"accelZ"`
}

func (p observation) frame() frame   { return frame{p.Time, p.x.Float64, p.y.Float64, p.z.Float64} }
func (p observation) complete() bool { return p.x.Valid && p.y.Valid && p.z.Valid }
func (f frame) norm() float64        { return math.Hypot(math.Hypot(f.X, f.Y), f.Z) }

type event struct {
	poses  []frame
	Kind   string  `json:"kind"`
	Start  int64   `json:"start"`
	Time   int64   `json:"time"`
	Amount float64 `json:"amount"`
}

type distribution struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean"`
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	SD    float64 `json:"sd"`
	m2    float64
}

func (d *distribution) add(v float64) {
	if d.Count == 0 || d.Low > v {
		d.Low = v
	}
	if d.Count == 0 || d.High < v {
		d.High = v
	}
	d.Count++
	delta := v - d.Mean
	d.Mean += delta / float64(d.Count)
	d.m2 += delta * (v - d.Mean)
}

type timeline struct {
	Samples []latestReading          `json:"samples"`
	Stats   map[string]*distribution `json:"stats"`
	Frames  []frame                  `json:"frames"`
	Events  []event                  `json:"events"`
	Omitted int                      `json:"omitted"`
}

const eventLimit = 200

type detector struct {
	*timeline
	last      observation
	warm, dry []moment
	lastAlert map[string]int64
	frameSlot int64
}

func (d *detector) alert(kind string, from, at int64, amount float64) bool {
	if previous, ok := d.lastAlert[kind]; ok && kind != "gap" && at-previous < 300 {
		return false
	}
	d.lastAlert[kind] = at
	e := event{Kind: kind, Start: from, Time: at, Amount: amount}
	if len(d.Events) < eventLimit {
		d.Events = append(d.Events, e)
	} else {
		d.Events[d.Omitted%eventLimit] = e
		d.Omitted++
	}
	return true
}

// Retain candidate extremes over ten minutes. A gap breaks continuity.
func candidates(q []moment, p moment) []moment {
	for len(q) > 0 && p.t-q[0].t > 600 {
		q = q[1:]
	}
	for len(q) > 0 && q[len(q)-1].v <= p.v {
		q = q[:len(q)-1]
	}
	return append(q, p)
}

func (d *detector) inspect(p observation, start, step, gap int64) {
	last := d.last
	if last.Time >= 0 && p.Time-last.Time > gap {
		d.alert("gap", last.Time, p.Time, float64(p.Time-last.Time))
		d.warm = nil
		d.dry = nil
		last = observation{}
	}
	d.warm = candidates(d.warm, moment{p.Time, p.Temperature})
	d.dry = candidates(d.dry, moment{p.Time, -p.Humidity})
	if delta := p.Temperature - d.warm[0].v; delta <= -2 && d.alert("cooling", d.warm[0].t, p.Time, delta) {
		d.warm = d.warm[len(d.warm)-1:]
	}
	if delta := p.Humidity + d.dry[0].v; delta >= 10 && d.alert("humidity", d.dry[0].t, p.Time, delta) {
		d.dry = d.dry[len(d.dry)-1:]
	}
	if p.complete() {
		current := p.frame()
		n := current.norm()
		moved := false
		if n < 0.8 || n > 1.2 {
			if !last.complete() || math.Abs(last.frame().norm()-1) <= 0.2 {
				moved = d.alert("motion", p.Time, p.Time, n)
			}
		} else if last.complete() {
			prev := last.frame()
			m := prev.norm()
			if m >= 0.85 && m <= 1.15 && n >= 0.85 && n <= 1.15 {
				cosine := (prev.X*current.X + prev.Y*current.Y + prev.Z*current.Z) / (m * n)
				angle := math.Acos(max(-1, min(1, cosine))) * 180 / math.Pi
				if angle >= 25 {
					moved = d.alert("rotation", prev.Time, p.Time, angle)
				}
			}
		}
		slot := (p.Time - start) / step
		if moved {
			e := &d.Events[(len(d.Events)+d.Omitted-1)%eventLimit]
			if last.complete() {
				e.poses = append(e.poses, last.frame())
			}
			e.poses = append(e.poses, current)
		}
		if len(d.Frames) > 0 && slot == d.frameSlot {
			d.Frames[len(d.Frames)-1] = current
		} else {
			d.Frames = append(d.Frames, current)
		}
		d.frameSlot = slot
	}
	d.last = p
}

var channels = []string{"temperature", "humidity", "pressure", "dewPoint", "accelX", "accelY", "accelZ", "acceleration"}

func meanOf(s summary) *float64 {
	if s.n == 0 {
		return nil
	}
	return &s.mean
}

// Scan in measurement order once. Chart means, full-resolution statistics,
// event detection and sampled (never averaged) poses share the same snapshot.
func (s *store) explore(ctx context.Context, start, end, now int64) (map[string]*timeline, error) {
	if start < 0 || end <= start || end-start > 366*86400 {
		return nil, problem{400, "Choose a range up to 366 days"}
	}
	cfg, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	gap := cfg.Stale
	if gap <= 0 {
		gap = 600
	}
	rows, err := s.QueryContext(ctx, `SELECT mac, measured,temperature,humidity,pressure,accel_x,accel_y,accel_z
 FROM sensors CROSS JOIN readings USING(mac) WHERE NOT hidden AND measured BETWEEN
 COALESCE((SELECT MAX(r.measured) FROM readings r WHERE r.mac=sensors.mac AND r.measured<?), ?) AND ?
 ORDER BY sensors.mac,readings.measured,readings.id`, start, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]*timeline{}
	step := (end-start)/480 + 1
	var current string
	var d detector
	var group [8]summary
	var first int64
	flush := func() {
		if group[0].n == 0 {
			return
		}
		d.Samples = append(d.Samples, latestReading{
			point:    point{first, group[0].mean, group[1].mean, group[2].mean},
			DewPoint: meanOf(group[3]), AccelX: meanOf(group[4]), AccelY: meanOf(group[5]), AccelZ: meanOf(group[6]), Acceleration: meanOf(group[7]),
		})
		group = [8]summary{}
	}
	finish := func() {
		if current == "" {
			return
		}
		flush()
		if until := min(end, now); until >= start && until-d.last.Time > gap {
			d.alert("gap", d.last.Time, until, float64(until-d.last.Time))
		}
		for _, v := range d.Stats {
			v.SD = math.Sqrt(max(0, v.m2/float64(v.Count)))
		}
		if d.Omitted > 0 {
			i := d.Omitted % eventLimit
			d.Events = slices.Concat(d.Events[i:], d.Events[:i])
		}
		for _, e := range d.Events {
			d.Frames = append(d.Frames, e.poses...)
		}
		slices.SortStableFunc(d.Frames, func(a, b frame) int { return cmp.Compare(a.Time, b.Time) })
		d.Frames = slices.Compact(d.Frames)
		if len(d.Samples) == 0 && len(d.Events) == 0 {
			delete(result, current)
		}
	}
	var p observation
	for rows.Next() {
		var mac string
		if err = rows.Scan(&mac, &p.Time, &p.Temperature, &p.Humidity, &p.Pressure, &p.x, &p.y, &p.z); err != nil {
			return nil, err
		}
		if current != mac {
			finish()
			current = mac
			t := &timeline{Samples: []latestReading{}, Stats: map[string]*distribution{}, Frames: []frame{}, Events: []event{}}
			result[mac] = t
			d = detector{last: observation{point: point{Time: -1}}, timeline: t, lastAlert: map[string]int64{}}
		}
		if p.Time < start {
			d.last.Time = p.Time
			continue
		}
		if (p.Time-start)/step != (first-start)/step {
			flush()
		}
		if group[0].n == 0 {
			first = p.Time
		}
		d.inspect(p, start, step, gap)
		env := p.values()
		values := [8]float64{env[0], env[1], env[2], env[3], p.x.Float64, p.y.Float64, p.z.Float64, p.frame().norm()}
		valid := [8]bool{true, true, true, true, p.x.Valid, p.y.Valid, p.z.Valid, p.complete()}
		for i, v := range values {
			if !valid[i] || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			group[i].add(v)
			key := channels[i]
			if d.Stats[key] == nil {
				d.Stats[key] = &distribution{}
			}
			d.Stats[key].add(v)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	finish()
	return result, nil
}
