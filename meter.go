// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/silverbaum/ruuvi-dash/internal/db"
)

const (
	meterMaxUploadBytes   = 5 << 20  // 5 MiB upload limit
	meterMaxXLSXUnzipSize = 50 << 20 // 50 MiB uncompressed safety cap against zip bombs
)

type parsedMeterRow struct {
	Start int64
	End   int64
	KWh   float64
	SpotC *float64
}

type parsedMeterFile struct {
	Format         string
	Rows           []parsedMeterRow
	SkippedBlank   int
	ResolutionSec  int64
	TotalKWh       float64
	First          int64
	Last           int64
	Gaps           int
	HasSpotPrice   bool
	WeightedSpotC  *float64
	MarketAvgSpotC *float64
	CaptureRatio   *float64
}

type meterImportResult struct {
	DryRun         bool     `json:"dryRun"`
	Committed      bool     `json:"committed"`
	ImportID       *int64   `json:"importId"`
	SHA256         string   `json:"sha256"`
	DuplicateFile  bool     `json:"duplicateFile"`
	Filename       string   `json:"filename"`
	Format         string   `json:"format"`
	Rows           int      `json:"rows"`
	SkippedBlank   int      `json:"skippedBlank"`
	First          int64    `json:"first"`
	Last           int64    `json:"last"`
	ResolutionSec  int64    `json:"resolutionSec"`
	TotalKWh       float64  `json:"totalKWh"`
	Gaps           int      `json:"gaps"`
	Overlaps       int      `json:"overlaps"`
	HasSpotPrice   bool     `json:"hasSpotPrice"`
	WeightedSpotC  *float64 `json:"weightedSpotC"`
	MarketAvgSpotC *float64 `json:"marketAvgSpotC"`
	CaptureRatio   *float64 `json:"captureRatio"`
	BackfillQueued bool     `json:"backfillQueued"`
}

func isZipMagic(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 0x03 && data[3] == 0x04
}

// parseMeterFile parses either a CSV (Datahub or generic) or XLSX meter export into UTC rows.
func parseMeterFile(filename string, data []byte) (*parsedMeterFile, error) {
	if len(data) == 0 {
		return nil, problem{400, "Uploaded file is empty"}
	}
	var table [][]string
	var format string
	var err error
	if isZipMagic(data) || strings.EqualFold(filepath.Ext(filename), ".xlsx") {
		format = "xlsx"
		table, err = readXLSXTable(data)
	} else {
		format = "csv"
		table, err = readCSVTable(data)
	}
	if err != nil {
		return nil, err
	}
	parsed, err := parseMeterTable(table)
	if err != nil {
		return nil, err
	}
	parsed.Format = format
	return parsed, nil
}

func readCSVTable(data []byte) ([][]string, error) {
	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	// Sniff delimiter from the first non-empty lines.
	delim := detectCSVDelimiter(data)
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, problem{400, "Could not parse CSV file"}
	}
	return rows, nil
}

func detectCSVDelimiter(data []byte) rune {
	sc := bufio.NewScanner(bytes.NewReader(data))
	var sampleLines []string
	for sc.Scan() && len(sampleLines) < 20 {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			sampleLines = append(sampleLines, line)
		}
	}
	candidates := []rune{';', ',', '\t'}
	bestDelim := ','
	bestScore := -1
	for _, d := range candidates {
		score := 0
		for _, line := range sampleLines {
			inQuote := false
			count := 0
			for _, ch := range line {
				if ch == '"' {
					inQuote = !inQuote
				} else if !inQuote && ch == d {
					count++
				}
			}
			if count > 0 {
				score += count
			}
		}
		if score > bestScore {
			bestScore = score
			bestDelim = d
		}
	}
	return bestDelim
}

// readXLSXTable reads the first worksheet of an XLSX archive using Go stdlib only.
func readXLSXTable(data []byte) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, problem{400, "Invalid XLSX file"}
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}
	readEntry := func(name string) ([]byte, error) {
		f, ok := files[name]
		if !ok {
			return nil, nil
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		raw, err := io.ReadAll(io.LimitReader(rc, meterMaxXLSXUnzipSize+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > meterMaxXLSXUnzipSize {
			return nil, problem{400, "XLSX content exceeds size limit"}
		}
		return raw, nil
	}

	// Optional shared strings table.
	var shared []string
	if ssRaw, err := readEntry("xl/sharedStrings.xml"); err != nil {
		return nil, problem{400, "Invalid XLSX shared strings"}
	} else if len(ssRaw) > 0 {
		type siText struct {
			T string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		}
		type sst struct {
			SI []siText `xml:"si"`
		}
		var s sst
		if err := xml.Unmarshal(ssRaw, &s); err != nil {
			return nil, problem{400, "Invalid XLSX shared strings XML"}
		}
		shared = make([]string, len(s.SI))
		for i, item := range s.SI {
			if len(item.R) > 0 {
				var sb strings.Builder
				for _, r := range item.R {
					sb.WriteString(r.T)
				}
				shared[i] = sb.String()
			} else {
				shared[i] = item.T
			}
		}
	}

	dateStyles, err := readXLSXDateStyles(readEntry)
	if err != nil {
		return nil, err
	}

	sheetName := "xl/worksheets/sheet1.xml"
	if _, ok := files[sheetName]; !ok {
		var sheets []string
		for name := range files {
			if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
				sheets = append(sheets, name)
			}
		}
		if len(sheets) > 0 {
			slices.Sort(sheets)
			sheetName = sheets[0]
		}
	}
	sheetRaw, err := readEntry(sheetName)
	if err != nil || len(sheetRaw) == 0 {
		return nil, problem{400, "XLSX file has no worksheet"}
	}

	type xlsxCell struct {
		Ref string `xml:"r,attr"`
		T   string `xml:"t,attr"`
		S   int    `xml:"s,attr"`
		V   string `xml:"v"`
		IS  struct {
			T string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		} `xml:"is"`
	}
	type xlsxRow struct {
		Cells []xlsxCell `xml:"c"`
	}
	type worksheet struct {
		Rows []xlsxRow `xml:"sheetData>row"`
	}
	var ws worksheet
	if err := xml.Unmarshal(sheetRaw, &ws); err != nil {
		return nil, problem{400, "Invalid XLSX worksheet XML"}
	}

	table := make([][]string, 0, len(ws.Rows))
	for _, r := range ws.Rows {
		if len(r.Cells) == 0 {
			continue
		}
		var row []string
		for idx, c := range r.Cells {
			col := idx
			if c.Ref != "" {
				if parsedCol := xlsxColIndex(c.Ref); parsedCol >= 0 {
					col = parsedCol
				}
			}
			if col >= xlsxMaxColumns {
				return nil, problem{400, "XLSX cell reference beyond the last Excel column"}
			}
			for len(row) <= col {
				row = append(row, "")
			}
			var val string
			switch c.T {
			case "s":
				if si, err := strconv.Atoi(strings.TrimSpace(c.V)); err == nil && si >= 0 && si < len(shared) {
					val = shared[si]
				}
			case "inlineStr":
				if len(c.IS.R) > 0 {
					var sb strings.Builder
					for _, run := range c.IS.R {
						sb.WriteString(run.T)
					}
					val = sb.String()
				} else {
					val = c.IS.T
				}
			case "", "n":
				val = c.V
				if dateStyles[c.S] {
					if ts, ok := excelSerialToWallClock(c.V); ok {
						val = ts
					}
				}
			default:
				val = c.V
			}
			row[col] = val
		}
		table = append(table, row)
	}
	return table, nil
}

const xlsxMaxColumns = 16384

var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

func excelSerialToWallClock(v string) (string, bool) {
	serial, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || serial < 61 || serial > 2958465 {
		return "", false
	}
	t := time.Unix(excelEpoch.Unix()+int64(math.Round(serial*86400)), 0).UTC()
	return t.Format("2006-01-02 15:04:05"), true
}

// readXLSXDateStyles returns the cellXfs style indexes whose number format renders a date or time.
func readXLSXDateStyles(readEntry func(string) ([]byte, error)) (map[int]bool, error) {
	raw, err := readEntry("xl/styles.xml")
	if err != nil {
		return nil, problem{400, "Invalid XLSX styles"}
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var styles struct {
		NumFmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		CellXfs []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if err := xml.Unmarshal(raw, &styles); err != nil {
		return nil, problem{400, "Invalid XLSX styles XML"}
	}
	custom := make(map[int]string, len(styles.NumFmts))
	for _, f := range styles.NumFmts {
		custom[f.ID] = f.Code
	}
	dates := make(map[int]bool)
	for i, xf := range styles.CellXfs {
		if code, ok := custom[xf.NumFmtID]; ok {
			dates[i] = isDateFormatCode(code)
		} else {
			dates[i] = isBuiltinDateFormat(xf.NumFmtID)
		}
	}
	return dates, nil
}

func isBuiltinDateFormat(id int) bool {
	return (id >= 14 && id <= 22) || (id >= 27 && id <= 36) || (id >= 45 && id <= 47) || (id >= 50 && id <= 58)
}

func isDateFormatCode(code string) bool {
	var plain strings.Builder
	quoted, bracketed, literal := false, false, false
	for _, r := range code {
		switch {
		case literal:
			literal = false
		case r == '\\' || r == '_' || r == '*':
			literal = !quoted
		case r == '"':
			quoted = !quoted
		case quoted:
		case r == '[':
			bracketed = true
		case r == ']':
			bracketed = false
		case !bracketed:
			plain.WriteRune(unicode.ToLower(r))
		}
	}
	p := plain.String()
	return p != "general" && strings.ContainsAny(p, "ydhs")
}

func xlsxColIndex(ref string) int {
	col := 0
	found := false
	for i := 0; i < len(ref) && col <= xlsxMaxColumns; i++ {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
			found = true
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
			found = true
		} else {
			break
		}
	}
	if !found {
		return -1
	}
	return col - 1
}

type columnMap struct {
	headerRow int
	startCol  int
	endCol    int
	kwhCol    int
	spotCol   int
}

func normalizeHeader(s string) string {
	s = strings.TrimPrefix(s, "\uFEFF")
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, "-", " ")
	return strings.Join(strings.Fields(s), " ")
}

func detectColumns(table [][]string) (columnMap, bool) {
	limit := min(len(table), 25)
	for r := 0; r < limit; r++ {
		row := table[r]
		cm := columnMap{headerRow: r, startCol: -1, endCol: -1, kwhCol: -1, spotCol: -1}
		for c, raw := range row {
			h := normalizeHeader(raw)
			if h == "" {
				continue
			}
			switch {
			case cm.startCol < 0 && (h == "start" || h == "start time" || h == "starttime" ||
				h == "alkuaika" || h == "aika" || h == "time" || h == "timestamp" ||
				h == "datetime" || h == "date" || h == "pvm" ||
				strings.HasPrefix(h, "alkuaika") || strings.HasPrefix(h, "start time") ||
				strings.HasPrefix(h, "aikaleima")):
				cm.startCol = c
			case cm.endCol < 0 && (h == "end" || h == "end time" || h == "endtime" ||
				h == "loppuaika" || strings.HasPrefix(h, "loppuaika") || strings.HasPrefix(h, "end time")):
				cm.endCol = c
			case cm.spotCol < 0 && (h == "price" || h == "hinta" || strings.Contains(h, "spot") ||
				strings.HasPrefix(h, "price ") || strings.HasPrefix(h, "hinta ")):
				cm.spotCol = c
			case cm.kwhCol < 0 && (h == "consumption" || h == "kwh" || h == "kulutus" ||
				h == "määrä" || h == "maara" || h == "energy" || h == "quantity" ||
				h == "value" || h == "amount" || strings.Contains(h, "kwh") ||
				strings.Contains(h, "kulutus") || strings.Contains(h, "määrä") || strings.Contains(h, "consumption")):
				cm.kwhCol = c
			}
		}
		if cm.startCol >= 0 && cm.kwhCol >= 0 {
			return cm, true
		}
	}
	return columnMap{}, false
}

func parseLocaleFloat(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\u00A0", "")
	s = strings.ReplaceAll(s, " ", "")
	// Handle European decimal comma (and optional dot thousands separator if both present).
	if strings.Contains(s, ",") && strings.Contains(s, ".") {
		if strings.LastIndex(s, ",") > strings.LastIndex(s, ".") {
			s = strings.ReplaceAll(s, ".", "")
			s = strings.ReplaceAll(s, ",", ".")
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
	} else {
		s = strings.ReplaceAll(s, ",", ".")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !isFinite(v) {
		return 0, fmt.Errorf("invalid number %q", raw)
	}
	return v, nil
}

type parsedTime struct {
	hasTZ     bool
	utcSec    int64
	localKey  string
	ambiguous bool
	summerSec int64 // EEST (+03:00), earlier UTC instant
	winterSec int64 // EET (+02:00), later UTC instant
	year      int
	month     time.Month
	day       int
	hour      int
	minute    int
	second    int
}

var (
	tzLayouts = []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04Z07:00",
		"2006-01-02T15:04:05-0700",
		"2006-01-02 15:04:05-0700",
	}
	localLayouts = []string{
		"2.1.2006 15:04:05",
		"2.1.2006 15:04",
		"02.01.2006 15:04:05",
		"02.01.2006 15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
	}
	eestZone = time.FixedZone("EEST", 3*3600)
	eetZone  = time.FixedZone("EET", 2*3600)
)

func parseMeterTimestamp(raw string) (parsedTime, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedTime{}, errors.New("empty timestamp")
	}
	// Check explicit timezone formats first (Datahub UTC ISO etc.).
	for _, layout := range tzLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return parsedTime{hasTZ: true, utcSec: t.UTC().Unix()}, nil
		}
	}
	// Try local Europe/Helsinki wall-clock formats.
	var wall time.Time
	matched := false
	for _, layout := range localLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			wall = t
			matched = true
			break
		}
	}
	if !matched {
		return parsedTime{}, fmt.Errorf("unrecognized timestamp %q", raw)
	}
	y, mo, d := wall.Date()
	h, mi, sec := wall.Clock()
	matchesWall := func(cand time.Time, expectedOffset int) bool {
		loc := cand.In(helsinkiLoc)
		_, off := loc.Zone()
		return off == expectedOffset &&
			loc.Year() == y && loc.Month() == mo && loc.Day() == d &&
			loc.Hour() == h && loc.Minute() == mi && loc.Second() == sec
	}
	candSummer := time.Date(y, mo, d, h, mi, sec, 0, eestZone)
	candWinter := time.Date(y, mo, d, h, mi, sec, 0, eetZone)
	okSummer := matchesWall(candSummer, 3*3600)
	okWinter := matchesWall(candWinter, 2*3600)

	switch {
	case okSummer && okWinter:
		return parsedTime{
			localKey:  fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d", y, mo, d, h, mi, sec),
			ambiguous: true,
			summerSec: candSummer.UTC().Unix(),
			winterSec: candWinter.UTC().Unix(),
			year:      y, month: mo, day: d, hour: h, minute: mi, second: sec,
		}, nil
	case okSummer:
		return parsedTime{
			utcSec: candSummer.UTC().Unix(),
			year:   y, month: mo, day: d, hour: h, minute: mi, second: sec,
		}, nil
	case okWinter:
		return parsedTime{
			utcSec: candWinter.UTC().Unix(),
			year:   y, month: mo, day: d, hour: h, minute: mi, second: sec,
		}, nil
	default:
		return parsedTime{}, fmt.Errorf("non-existent Europe/Helsinki DST timestamp %q", raw)
	}
}

func parseMeterTable(table [][]string) (*parsedMeterFile, error) {
	cm, ok := detectColumns(table)
	if !ok {
		return nil, problem{400, "Could not detect timestamp and kWh columns in file header"}
	}

	type rawRecord struct {
		rowNum   int
		start    parsedTime
		hasEnd   bool
		end      parsedTime
		kwh      float64
		spotC    *float64
		startRaw string
	}

	var recs []rawRecord
	skippedBlank := 0
	ambCounts := make(map[string]int)

	for r := cm.headerRow + 1; r < len(table); r++ {
		row := table[r]
		if len(row) <= cm.startCol {
			continue
		}
		startRaw := strings.TrimSpace(row[cm.startCol])
		if startRaw == "" {
			continue
		}
		var kwhRaw string
		if cm.kwhCol < len(row) {
			kwhRaw = strings.TrimSpace(row[cm.kwhCol])
		}
		if kwhRaw == "" {
			skippedBlank++
			continue
		}
		kwh, err := parseLocaleFloat(kwhRaw)
		if err != nil {
			return nil, problem{400, fmt.Sprintf("Row %d: invalid kWh value %q", r+1, kwhRaw)}
		}
		if kwh < 0 {
			return nil, problem{400, fmt.Sprintf("Row %d: negative consumption is not allowed", r+1)}
		}
		st, err := parseMeterTimestamp(startRaw)
		if err != nil {
			return nil, problem{400, fmt.Sprintf("Row %d: %v", r+1, err)}
		}
		var en parsedTime
		hasEnd := false
		if cm.endCol >= 0 && cm.endCol < len(row) && strings.TrimSpace(row[cm.endCol]) != "" {
			en, err = parseMeterTimestamp(row[cm.endCol])
			if err != nil {
				return nil, problem{400, fmt.Sprintf("Row %d end time: %v", r+1, err)}
			}
			hasEnd = true
		}
		var spotPtr *float64
		if cm.spotCol >= 0 && cm.spotCol < len(row) && strings.TrimSpace(row[cm.spotCol]) != "" {
			sp, err := parseLocaleFloat(row[cm.spotCol])
			if err != nil {
				return nil, problem{400, fmt.Sprintf("Row %d: invalid spot price %q", r+1, row[cm.spotCol])}
			}
			spotPtr = &sp
		}
		if st.ambiguous {
			ambCounts[st.localKey]++
		}
		recs = append(recs, rawRecord{
			rowNum: r + 1, start: st, hasEnd: hasEnd, end: en,
			kwh: kwh, spotC: spotPtr, startRaw: startRaw,
		})
	}
	if len(recs) == 0 {
		return nil, problem{400, "No meter consumption rows found in file"}
	}

	// Validate repeated October DST timestamps: must appear in ordered pairs (never lone or >2).
	for key, cnt := range ambCounts {
		if cnt != 2 {
			return nil, problem{400, fmt.Sprintf("Ambiguous repeated DST timestamp %s (appeared %d time(s); expected 2 in order)", key, cnt)}
		}
	}

	// Resolve start timestamps in file order (1st occurrence of repeated hour -> EEST, 2nd -> EET).
	ambSeen := make(map[string]int, len(ambCounts))
	starts := make([]int64, len(recs))
	isFirstAmb := make([]bool, len(recs))
	for i, rec := range recs {
		if rec.start.ambiguous {
			ambSeen[rec.start.localKey]++
			if ambSeen[rec.start.localKey] == 1 {
				starts[i] = rec.start.summerSec
				isFirstAmb[i] = true
			} else {
				starts[i] = rec.start.winterSec
			}
		} else {
			starts[i] = rec.start.utcSec
		}
	}

	resSec := inferMeterResolution(starts)
	slotLen := meterSlotLengths(starts, resSec)

	rows := make([]parsedMeterRow, 0, len(recs))
	seenStarts := make(map[int64]bool, len(recs))
	var totalKWh, wNum, wDen, avgSum, avgN float64

	for i, rec := range recs {
		st := starts[i]
		if seenStarts[st] {
			return nil, problem{400, fmt.Sprintf("Row %d: duplicate timestamp %q", rec.rowNum, rec.startRaw)}
		}
		seenStarts[st] = true

		if st%900 != 0 {
			return nil, problem{400, fmt.Sprintf("Row %d: start time must fall on a quarter hour", rec.rowNum)}
		}
		en := st + slotLen[st]
		if rec.hasEnd {
			var ok bool
			if en, ok = explicitMeterEnd(rec.end, st, isFirstAmb[i]); !ok {
				return nil, problem{400, fmt.Sprintf("Row %d: interval must be 15 or 60 minutes", rec.rowNum)}
			}
		}
		if en-st == 3600 && st%3600 != 0 {
			return nil, problem{400, fmt.Sprintf("Row %d: hourly reading must start on the hour", rec.rowNum)}
		}
		if rec.kwh > maxMeterKW*float64(en-st)/3600 {
			return nil, problem{400, fmt.Sprintf("Row %d: %s kWh in %d minutes is not a plausible reading", rec.rowNum, strconv.FormatFloat(rec.kwh, 'g', 4, 64), (en-st)/60)}
		}
		if rec.spotC != nil && (*rec.spotC < minMeterSpotC || *rec.spotC > maxMeterSpotC) {
			return nil, problem{400, fmt.Sprintf("Row %d: spot price %s c/kWh is outside the market range", rec.rowNum, strconv.FormatFloat(*rec.spotC, 'g', 4, 64))}
		}
		rows = append(rows, parsedMeterRow{Start: st, End: en, KWh: rec.kwh, SpotC: rec.spotC})
		totalKWh += rec.kwh
		if rec.spotC != nil {
			wNum += rec.kwh * (*rec.spotC)
			wDen += rec.kwh
			quarters := float64(en-st) / 900
			avgSum += *rec.spotC * quarters
			avgN += quarters
		}
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].Start < rows[j].Start })
	if i := firstMeterOverlap(rows); i >= 0 {
		return nil, problem{400, fmt.Sprintf("Readings starting %s and %s overlap", meterTime(rows[i-1].Start), meterTime(rows[i].Start))}
	}

	// Count missing interval gaps between consecutive sorted rows.
	gaps := 0
	for i := 1; i < len(rows); i++ {
		if diff := rows[i].Start - rows[i-1].End; diff > 0 {
			step := rows[i-1].End - rows[i-1].Start
			gaps += int((diff + step - 1) / step)
		}
	}

	out := &parsedMeterFile{
		Rows:          rows,
		SkippedBlank:  skippedBlank,
		ResolutionSec: resSec,
		TotalKWh:      totalKWh,
		First:         rows[0].Start,
		Last:          rows[len(rows)-1].End,
		Gaps:          gaps,
		HasSpotPrice:  avgN > 0,
	}
	if avgN > 0 && wDen > 0 {
		wAvg := wNum / wDen
		mAvg := avgSum / avgN
		out.WeightedSpotC = floatPtr(wAvg)
		out.MarketAvgSpotC = floatPtr(mAvg)
		if mAvg > 0.01 {
			out.CaptureRatio = floatPtr(wAvg / mAvg)
		}
	}
	return out, nil
}

const (
	maxMeterKW    = 1000
	minMeterSpotC = -100
	maxMeterSpotC = 1000
)

// explicitMeterEnd accepts a 15- or 60-minute interval. Finnish exports label the end of
// the first repeated October hour 04:00, which is already EET, so its last row reads an
// hour too long and is taken as one interval.
func explicitMeterEnd(end parsedTime, st int64, firstRepeatedHour bool) (int64, bool) {
	candidates := []int64{end.utcSec}
	if end.ambiguous {
		candidates = []int64{end.summerSec, end.winterSec}
	}
	for _, c := range candidates {
		switch d := c - st; {
		case d == 900 || d == 3600:
			return c, true
		case firstRepeatedHour && d == 7200:
			return st + 3600, true
		case firstRepeatedHour && d == 4500:
			return st + 900, true
		}
	}
	return 0, false
}

// mergeMeterRanges counts new rows that replace a stored reading with the same start
// and reports the first new row whose interval would overlap another after the import.
// Overlaps among stored rows alone are not the new file's fault and are ignored.
func mergeMeterRanges(existing []db.MeterReading, rows []parsedMeterRow) (int, []int64) {
	merged := make(map[int64]parsedMeterRow, len(existing)+len(rows))
	isNew := make(map[int64]bool, len(rows))
	for _, e := range existing {
		merged[e.Start] = parsedMeterRow{Start: e.Start, End: e.End}
	}
	replaced := 0
	for _, r := range rows {
		if _, ok := merged[r.Start]; ok {
			replaced++
		}
		merged[r.Start] = r
		isNew[r.Start] = true
	}
	all := slices.SortedFunc(maps.Values(merged), func(x, y parsedMeterRow) int { return cmp.Compare(x.Start, y.Start) })
	var reach parsedMeterRow
	for i, r := range all {
		if i > 0 && r.Start < reach.End && (isNew[r.Start] || isNew[reach.Start]) {
			if isNew[r.Start] {
				return replaced, []int64{r.Start, reach.Start}
			}
			return replaced, []int64{reach.Start, r.Start}
		}
		if r.End > reach.End {
			reach = r
		}
	}
	return replaced, nil
}

func checkMeterOverlaps(ctx context.Context, q *db.Queries, gateway string, parsed *parsedMeterFile) (int, error) {
	existing, err := q.MeterReadingsRange(ctx, db.MeterReadingsRangeParams{
		Gateway: gateway,
		Start:   parsed.First - 3600,
		Start_2: parsed.Last,
	})
	if err != nil {
		return 0, err
	}
	overlaps, conflict := mergeMeterRanges(existing, parsed.Rows)
	if conflict != nil {
		return 0, problem{400, fmt.Sprintf("The reading starting %s overlaps an imported reading starting %s with a different interval", meterTime(conflict[0]), meterTime(conflict[1]))}
	}
	return overlaps, nil
}

func firstMeterOverlap(rows []parsedMeterRow) int {
	for i := 1; i < len(rows); i++ {
		if rows[i].Start < rows[i-1].End {
			return i
		}
	}
	return -1
}

func meterTime(ts int64) string {
	return time.Unix(ts, 0).In(helsinkiLoc).Format("2.1.2006 15:04")
}

// meterSlotLengths gives each start its own interval length, so a file that switches
// from hourly to quarter-hour metering keeps both resolutions. A slot ends at the next
// start when that is a whole quarter or hour away; across a gap or at the end of the
// file it repeats the previous slot's length.
func meterSlotLengths(starts []int64, fallback int64) map[int64]int64 {
	sorted := slices.Clone(starts)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	lengths := make(map[int64]int64, len(sorted))
	prev := fallback
	for i, st := range sorted {
		length := prev
		if i+1 < len(sorted) {
			if d := sorted[i+1] - st; d == 900 || d == 3600 {
				length = d
			}
		}
		lengths[st] = length
		prev = length
	}
	return lengths
}

func inferMeterResolution(starts []int64) int64 {
	if len(starts) < 2 {
		return 3600
	}
	sorted := append([]int64(nil), starts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var c900, c3600 int
	for i := 1; i < len(sorted); i++ {
		switch sorted[i] - sorted[i-1] {
		case 900:
			c900++
		case 3600:
			c3600++
		}
	}
	if c900 > c3600 {
		return 900
	}
	return 3600
}

// adminEnergyImportHandler handles POST /api/admin/energy/import?dry_run=1 (preview) and commit.
func (a *app) adminEnergyImportHandler(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	gw, err := a.resolveGateway(ctx, r, true)
	if err != nil {
		return err
	}
	dryRun := r.URL.Query().Get("dry_run") == "1"

	// Enforce strict 5 MiB upload limit.
	r.Body = http.MaxBytesReader(w, r.Body, meterMaxUploadBytes+64*1024)
	if err := r.ParseMultipartForm(meterMaxUploadBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return problem{413, "Uploaded file exceeds 5 MiB limit"}
		}
		return problem{400, "Expected multipart file upload"}
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return problem{400, "Missing file field in upload"}
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, meterMaxUploadBytes+1))
	if err != nil {
		return problem{400, "Failed to read uploaded file"}
	}
	if len(data) > meterMaxUploadBytes {
		return problem{413, "Uploaded file exceeds 5 MiB limit"}
	}

	filename := filepath.Base(header.Filename)
	if filename == "" || filename == "." || filename == "/" {
		filename = "meter-upload.csv"
	}
	if len(filename) > 200 {
		filename = filename[:200]
	}

	parsed, err := parseMeterFile(filename, data)
	if err != nil {
		return err
	}

	sumBytes := sha256.Sum256(data)
	sumHex := hex.EncodeToString(sumBytes[:])

	_, dupErr := a.MeterImportByHash(ctx, db.MeterImportByHashParams{Gateway: gw.mac, Sha256: sumBytes[:]})
	duplicateFile := dupErr == nil
	if dupErr != nil && !errors.Is(dupErr, sql.ErrNoRows) {
		return dupErr
	}

	overlaps, err := checkMeterOverlaps(ctx, a.Queries, gw.mac, parsed)
	if err != nil {
		return err
	}

	result := meterImportResult{
		DryRun:         dryRun,
		Committed:      false,
		SHA256:         sumHex,
		DuplicateFile:  duplicateFile,
		Filename:       filename,
		Format:         parsed.Format,
		Rows:           len(parsed.Rows),
		SkippedBlank:   parsed.SkippedBlank,
		First:          parsed.First,
		Last:           parsed.Last,
		ResolutionSec:  parsed.ResolutionSec,
		TotalKWh:       parsed.TotalKWh,
		Gaps:           parsed.Gaps,
		Overlaps:       overlaps,
		HasSpotPrice:   parsed.HasSpotPrice,
		WeightedSpotC:  parsed.WeightedSpotC,
		MarketAvgSpotC: parsed.MarketAvgSpotC,
		CaptureRatio:   parsed.CaptureRatio,
	}

	if dryRun {
		return respond(w, result)
	}
	if duplicateFile {
		return problem{409, "This exact file has already been imported"}
	}

	// Single atomic transaction for import metadata + all meter readings.
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := a.WithTx(tx)
	if err := gw.requireCurrent(ctx, q); err != nil {
		return err
	}
	// Another import may have committed since the preview above.
	if _, err := checkMeterOverlaps(ctx, q, gw.mac, parsed); err != nil {
		return err
	}
	importID, err := q.InsertMeterImport(ctx, db.InsertMeterImportParams{
		Gateway:  gw.mac,
		Sha256:   sumBytes[:],
		Filename: filename,
		Imported: a.now().Unix(),
		Rows:     int64(len(parsed.Rows)),
		First:    parsed.First,
		Last:     parsed.Last,
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return problem{409, "This exact file has already been imported"}
		}
		return err
	}
	for _, row := range parsed.Rows {
		if err := q.UpsertMeterReading(ctx, db.UpsertMeterReadingParams{
			Gateway:  gw.mac,
			Start:    row.Start,
			End:      row.End,
			Kwh:      row.KWh,
			SpotC:    ptrNullFloat(row.SpotC),
			ImportID: importID,
		}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	result.Committed = true
	result.ImportID = int64Ptr(importID)

	// Trigger background Elering backfill for missing spot prices in the imported range
	// when energy is enabled (and without blocking the HTTP response).
	if cfg, err := loadEnergyConfig(ctx, a.Queries, gw.mac); err == nil && cfg.Enabled && !cfg.FixedPriceC.Valid && a.allowBackfill {
		result.BackfillQueued = true
		if cfg.ForecastSource == "fmi" {
			a.wakeEnergyPoller()
		}
		area := cfg.Area
		first, last := parsed.First, parsed.Last
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			go func() {
				select {
				case <-a.done:
					cancel()
				case <-bgCtx.Done():
				}
			}()
			if _, err := a.backfillEleringPrices(bgCtx, area, first, last); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("energy backfill (%s): %v", area, err)
			}
		}()
	}

	a.notify()
	return respond(w, result)
}
