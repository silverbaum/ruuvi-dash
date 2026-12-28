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
	Count    int     `json:"count"`
	Mean     float64 `json:"mean"`
	Low      float64 `json:"low"`
	LowTime  int64   `json:"lowTime"`
	High     float64 `json:"high"`
	HighTime int64   `json:"highTime"`
	SD       float64 `json:"sd"`
	m2       float64
}

func (d *distribution) add(v float64, at int64) {
	if d.Count == 0 || d.Low > v {
		d.Low, d.LowTime = v, at
	}
	if d.Count == 0 || d.High < v {
		d.High, d.HighTime = v, at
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
	ed        eventDetector
	frameSlot int64
}

func newExploreDetector(t *timeline) detector {
	d := detector{timeline: t}
	d.ed = newEventDetector(func(e event, prev, curr observation) {
		if e.Kind == "motion" || e.Kind == "rotation" {
			if prev.complete() {
				e.poses = append(e.poses, prev.frame())
			}
			if curr.complete() {
				e.poses = append(e.poses, curr.frame())
			}
		}
		if len(d.Events) < eventLimit {
			d.Events = append(d.Events, e)
		} else {
			d.Events[d.Omitted%eventLimit] = e
			d.Omitted++
		}
	})
	return d
}

func (d *detector) alert(kind string, from, at int64, amount float64) bool {
	if d.ed.lastAlert == nil {
		d.ed = newEventDetector(func(e event, _, _ observation) {
			if len(d.Events) < eventLimit {
				d.Events = append(d.Events, e)
			} else {
				d.Events[d.Omitted%eventLimit] = e
				d.Omitted++
			}
		})
	}
	return d.ed.emit(kind, from, at, amount, observation{}, observation{})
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
	d.ed.inspect(p, gap)
	if p.complete() {
		current := p.frame()
		slot := (p.Time - start) / step
		if len(d.Frames) > 0 && slot == d.frameSlot {
			d.Frames[len(d.Frames)-1] = current
		} else {
			d.Frames = append(d.Frames, current)
		}
		d.frameSlot = slot
	}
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
 FROM sensors CROSS JOIN readings USING(mac) WHERE NOT hidden AND sensors.gateway IN (SELECT mac FROM gateways) AND measured BETWEEN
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
		if until := min(end, now); until >= start && d.ed.last.Time >= 0 && until-d.ed.last.Time > gap {
			d.alert("gap", d.ed.last.Time, until, float64(until-d.ed.last.Time))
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
			d = newExploreDetector(t)
		}
		if p.Time < start {
			d.ed.last.Time = p.Time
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
			d.Stats[key].add(v, p.Time)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	finish()
	return result, nil
}
