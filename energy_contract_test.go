// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type openAPIProperty struct {
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
}

func openAPIType(t reflect.Type) string {
	if strings.HasPrefix(t.Name(), "optField[") {
		f, _ := t.FieldByName("Value")
		return openAPIType(f.Type)
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int32, reflect.Int64:
		return "integer"
	case reflect.Float64:
		return "number"
	case reflect.Slice:
		return "array"
	}
	return "object"
}

func TestEnergyJSONMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("openapi.json")
	check(t, err)
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string                   `json:"required"`
				Properties map[string]openAPIProperty `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	check(t, json.Unmarshal(raw, &spec))
	input, ok := spec.Components.Schemas["EnergyConfigInput"]
	if !ok {
		t.Fatal("EnergyConfigInput missing from openapi.json")
	}
	if slices.Contains(input.Required, "price_source") || slices.Contains(input.Required, "fixed_price_c") {
		t.Fatal("EnergyConfigInput must allow omitting price_source and fixed_price_c")
	}
	for _, field := range []string{"margin_c", "transfer_day_c", "tax_c", "vat_percent"} {
		if slices.Contains(input.Required, field) {
			t.Fatalf("EnergyConfigInput must allow omitting spot tariff field %s", field)
		}
	}
	if input.Properties["price_source"].Type != "string" {
		t.Fatal("EnergyConfigInput price_source must be a string")
	}
	for name, v := range map[string]any{
		"EnergyConfig":       energyConfigJSON{},
		"EnergyPriceSlot":    energyPriceSlot{},
		"EnergySnapshot":     energySnapshot{},
		"AdminEnergy":        adminEnergyResponse{},
		"EnergyDay":          energyDay{},
		"EnergyProjection":   projection{},
		"EnergyOutlook":      energyOutlook{},
		"EnergyTips":         energyTips{},
		"EnergyModelSummary": energyModelSummary{},
		"BurnRate":           burnRate{},
		"EnergyPeriodStats":  energyPeriodStats{},
		"TauCheck":           tauCheck{},
		"CoastAdvice":        coastAdvice{},
		"TimingPeak":         timingPeak{},
		"MeterImportResult":  meterImportResult{},
		"ModelFitResult":     modelFitResult{},
	} {
		schema, ok := spec.Components.Schemas[name]
		if !ok {
			t.Errorf("schema %s missing from openapi.json", name)
			continue
		}
		typ := reflect.TypeOf(v)
		sent := map[string]bool{}
		for i := range typ.NumField() {
			f := typ.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if tag == "" || tag == "-" {
				continue
			}
			sent[tag] = true
			prop, ok := schema.Properties[tag]
			if !ok {
				t.Errorf("%s.%s is sent as %q but missing from openapi.json", name, f.Name, tag)
				continue
			}
			ft := f.Type
			nullable := ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Map || strings.HasPrefix(ft.Name(), "optField[")
			if nullable && !prop.Nullable {
				t.Errorf("%s.%s can be null but is not nullable in openapi.json", name, tag)
			}
			if !nullable && !slices.Contains(schema.Required, tag) {
				t.Errorf("%s.%s is always sent but not required in openapi.json", name, tag)
			}
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if prop.Type != "" && prop.Type != openAPIType(ft) {
				t.Errorf("%s.%s is %s in openapi.json but %s in Go", name, tag, prop.Type, openAPIType(ft))
			}
		}
		for prop := range schema.Properties {
			if !sent[prop] {
				t.Errorf("%s.%s is in openapi.json but never sent", name, prop)
			}
		}
		for _, req := range schema.Required {
			if !sent[req] {
				t.Errorf("%s requires %q, which is never sent", name, req)
			}
		}
	}
}
