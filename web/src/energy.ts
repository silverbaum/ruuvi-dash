// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import type { Schema } from './data'

export type EnergySnapshot = Schema['EnergySnapshot']
export type EnergyPriceSlot = Schema['EnergyPriceSlot']
export type PriceTier = EnergyPriceSlot['tier']

const HELSINKI_TZ = 'Europe/Helsinki'

const helsinkiTimeFmt = new Intl.DateTimeFormat('en-GB', {
  timeZone: HELSINKI_TZ,
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
})

const helsinkiDateFmt = new Intl.DateTimeFormat('en-GB', {
  timeZone: HELSINKI_TZ,
  day: 'numeric',
  month: 'short',
})

const helsinkiDayKeyFmt = new Intl.DateTimeFormat('en-CA', {
  timeZone: HELSINKI_TZ,
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
})

export function helsinkiTime(unixSec: number): string {
  return helsinkiTimeFmt.format(new Date(unixSec * 1000))
}

export function helsinkiDate(unixSec: number): string {
  return helsinkiDateFmt.format(new Date(unixSec * 1000))
}

export function helsinkiDayKey(unixSec: number): string {
  return helsinkiDayKeyFmt.format(new Date(unixSec * 1000))
}

export function helsinkiRange(startSec: number, endSec: number): string {
  return `${helsinkiTime(startSec)}–${helsinkiTime(endSec)}`
}

export function isHelsinkiMidnight(unixSec: number): boolean {
  return helsinkiTime(unixSec) === '00:00'
}

export function formatCents(v: number, digits = 1): string {
  return `${v.toFixed(digits)} c/kWh`
}

export function formatEur(v: number): string {
  return v < 0 ? `−€${Math.abs(v).toFixed(2)}` : `€${v.toFixed(2)}`
}

export function formatEurPerHour(v: number): string {
  return `${v.toFixed(2)} €/h`
}

export function formatKW(v: number): string {
  return `${v.toFixed(1)} kW`
}

export function formatKWh(v: number): string {
  return `${Math.round(v)} kWh`
}

export function formatFactor(v: number): string {
  return `${v.toFixed(1)}×`
}

export function formatTempC(v: number): string {
  return v < 0 ? `−${Math.abs(v).toFixed(1)} °C` : `${v.toFixed(1)} °C`
}

export function percentile(values: number[], p: number): number {
  if (!values.length) return 0
  const sorted = [...values].sort((a, b) => a - b)
  if (sorted.length === 1 || p <= 0) return sorted[0]
  if (p >= 100) return sorted[sorted.length - 1]
  const pos = (p / 100) * (sorted.length - 1)
  const lo = Math.floor(pos)
  const hi = Math.ceil(pos)
  if (lo === hi) return sorted[lo]
  const frac = pos - lo
  return sorted[lo] * (1 - frac) + sorted[hi] * frac
}

export function classifyPriceTier(
  allInC: number,
  p25: number,
  p75: number,
  refMedian: number,
  flatDay: boolean,
): PriceTier {
  if (flatDay) return 'normal'
  if (allInC <= p25 && allInC < refMedian) return 'cheap'
  if (allInC >= p75 && allInC > refMedian) return 'expensive'
  return 'normal'
}

export function isFlatSpread(values: number[], thresholdC = 1.5): boolean {
  if (values.length < 2) return true
  return percentile(values, 90) - percentile(values, 10) < thresholdC
}

export function demoEnergy(nowSec: number): EnergySnapshot {
  const nowQ = Math.floor(nowSec / 900) * 900
  const totalSlots = 128 // 32 hours
  const slots: EnergyPriceSlot[] = []
  const marginC = 0.45
  const taxC = 2.83

  const rawPrices: number[] = []
  for (let i = 0; i < totalSlots; i++) {
    const start = nowQ + i * 900
    const hh = Number(helsinkiTime(start).slice(0, 2))
    const mm = Number(helsinkiTime(start).slice(3, 5))
    const hourFrac = hh + mm / 60
    const transferC = hh >= 7 && hh < 22 ? 4.2 : 2.1
    // Winter diurnal curve: cheap 01-05, expensive 07-10 & 17-20
    let spotInclC =
      7.8 +
      5.2 * Math.exp(-Math.pow((hourFrac - 8.5) / 1.9, 2)) +
      7.4 * Math.exp(-Math.pow((hourFrac - 18.2) / 2.1, 2)) -
      5.6 * Math.exp(-Math.pow((hourFrac - 3.0) / 2.2, 2)) +
      0.8 * Math.sin(i * 0.27)
    if (i > 72) spotInclC *= 0.92
    const allInC = Math.max(0.4, spotInclC + marginC + transferC + taxC)
    rawPrices.push(allInC)
    const tempC = -16.2 + 2.4 * Math.sin((hourFrac - 14) * (Math.PI / 12))
    const estKW = 0.38 + 0.198 * Math.max(0, 14.1 - tempC)
    slots.push({
      start,
      end: start + 900,
      spotInclC,
      marginC,
      transferC,
      taxC,
      allInC,
      tier: 'normal',
      estKW,
      estCostEur: (estKW * 0.25 * allInC) / 100,
      tempC,
      tempSource: 'forecast',
    })
  }

  const p10 = percentile(rawPrices, 10)
  const p25 = percentile(rawPrices, 25)
  const p50 = percentile(rawPrices, 50)
  const p75 = percentile(rawPrices, 75)
  const p90 = percentile(rawPrices, 90)
  const hAvg = rawPrices.reduce((a, b) => a + b, 0) / rawPrices.length
  const flatDay = p90 - p10 < 1.5
  for (const sl of slots) {
    sl.tier = classifyPriceTier(sl.allInC, p25, p75, p50, flatDay)
  }

  const windows: Schema['CheapestWindow'][] = []
  for (const hours of [1, 2, 3, 4, 6]) {
    const k = hours * 4
    let bestIdx = 0
    let bestAvg = Infinity
    for (let i = 0; i <= slots.length - k; i++) {
      let s = 0
      for (let j = i; j < i + k; j++) s += slots[j].allInC
      const avg = s / k
      if (avg < bestAvg) {
        bestAvg = avg
        bestIdx = i
      }
    }
    windows.push({
      hours,
      start: slots[bestIdx].start,
      end: slots[bestIdx + k - 1].end,
      avgC: bestAvg,
      horizonAvgC: hAvg,
      saving6kWEur: Math.max(0, (6 * hours * (hAvg - bestAvg)) / 100),
    })
  }

  // Build peaks from demo expensive slots
  const peaks: Schema['TimingPeak'][] = []
  for (let i = 0; i < slots.length; i++) {
    if (slots[i].tier !== 'expensive') continue
    const lo = i
    while (i + 1 < slots.length && slots[i + 1].tier === 'expensive') i++
    const hi = i
    let sumP = 0
    let maxP = -Infinity
    let estKWh = 0
    let atStake = 0
    for (let j = lo; j <= hi; j++) {
      const sl = slots[j]
      sumP += sl.allInC
      if (sl.allInC > maxP) maxP = sl.allInC
      const qk = (sl.estKW ?? 0) * 0.25
      estKWh += qk
      if (sl.allInC > p50) atStake += (qk * (sl.allInC - p50)) / 100
    }
    const avgC = sumP / (hi - lo + 1)
    const durationMin = Math.round((slots[hi].end - slots[lo].start) / 60)
    const endIndoor = 14.1 - Math.min(2.2, (durationMin / 60) * 0.55)
    peaks.push({
      start: slots[lo].start,
      end: slots[hi].end,
      durationMin,
      avgC,
      maxC: maxP,
      estKWh,
      atStakeEur: atStake,
      coast: {
        mode: 'coast',
        message: `Can coast through ${helsinkiRange(slots[lo].start, slots[hi].end)} (indoor ≈ 14.1 → ${endIndoor.toFixed(1)} °C). Saves ≈ ${formatEur(Math.max(0.25, atStake * 0.9))}.`,
        tCoastHours: 7.4,
        endIndoorC: endIndoor,
        preheatDeltaC: null,
        preheatStart: null,
        preheatEnd: null,
        preheatAvgC: null,
        preheatKWh: null,
        savingEur: Math.max(0.25, atStake * 0.9),
      },
    })
  }
  peaks.sort((a, b) => b.atStakeEur - a.atStakeEur)

  const cur = slots[0]
  return {
    enabled: true,
    publicVisible: true,
    demo: true,
    spotOnly: false,
    outlook: {
      days: [146, 122, 98, 105, 126, 133, 120].map((kWh, i) => {
        const spread = kWh * (0.12 + 0.04 * i)
        const price = i ? 0.14 : 24.8 / kWh
        return {
          start: nowSec + i * 86400,
          kWh,
          low: kWh - spread,
          high: kWh + spread,
          euro: kWh * price,
          euroLow: (kWh - spread) * price,
          euroHigh: (kWh + spread) * price,
          estimated: i > 0,
          measured: false,
        }
      }),
      weekKWh: 850,
      weekLow: 740,
      weekHigh: 960,
      weekEuro: 123.36,
      weekEuroLow: 107,
      weekEuroHigh: 139,
      weekDays: 7,
      expectedC: 14,
      priceBasis: 'simulated average',
    },
    now: nowSec,
    timezone: HELSINKI_TZ,
    area: 'FI',
    priceSource: 'elering',
    forecastSource: 'fmi',
    priceFeedError: '',
    forecastError: '',
    pricesUpdatedAt: nowSec - 600,
    forecastIssuedAt: nowSec - 1800,
    prices: slots,
    burn: {
      status: 'ready',
      message: '',
      measured: false,
      uncalibrated: false,
      forecastMode: 'forecast',
      usesHiddenSensor: false,
      nowKW: cur.estKW ?? 6.3,
      nowEurPerHour: ((cur.estKW ?? 6.3) * cur.allInC) / 100,
      priceNowC: cur.allInC,
      todayKWh: 146,
      todayEur: 24.8,
      pricedQuarters: 96,
      totalQuarters: 96,
      outdoorTemp: -16.2,
      outdoorName: 'Balcony',
      outdoorAge: 120,
      indoorTemp: 14.1,
      indoorCount: 3,
      occupancyMode: 'unoccupied',
      occupancySource: 'sensor',
      comparison: {
        weatherFactor: 1.3,
        priceFactor: 1.5,
        totalFactor: 1.95,
        typicalKWh: 112,
        typicalPriceC: 11.3,
        trailingDays: 30,
      },
    },
    timing: {
      flatDay,
      flatMessage: flatDay ? 'Little to gain from shifting today' : '',
      horizonAvgC: hAvg,
      horizonMedianC: p50,
      trailing30dMedianC: p50,
      p10C: p10,
      p25C: p25,
      p75C: p75,
      p90C: p90,
      windows,
      peaks: peaks.slice(0, 3),
      coastingStatus: 'ready',
      tauHours: 58,
      tauWarning: '',
    },
    model: {
      id: 0,
      created: nowSec - 2 * 86400,
      kind: 'fit',
      fittedFrom: nowSec - 90 * 86400,
      fittedTo: nowSec - 2 * 86400,
      baseKW: 0.38,
      uaKWPerK: 0.198,
      kneeC: null,
      uaColdKWPerK: null,
      capacityKWhPerK: 11.5,
      tauHours: 58,
      lagHours: 6,
      solarGainKWPerKWM2: 1.45,
      occKW: 0,
      residualSDKWhDay: 5.6,
      r2: 0.93,
      cvRMSE: 11.2,
      weeklyCVRMSE: 9.8,
      dailyBandPct: 18,
      weeklyBandPct: 9,
      days: 88,
      active: true,
    },
  }
}
