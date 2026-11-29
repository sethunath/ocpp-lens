// Package fields turns OCPP 1.6 payloads into readable name/value fields for the timeline.
// It is part of the 1.6 mapping layer: the only place that knows 1.6 payload shapes.
package fields

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// readingKeys names the array that holds meter readings, per action.
var readingKeys = map[string]string{"MeterValues": "meterValue", "StopTransaction": "transactionData"}

// Flatten returns the payload's scalar values as fields sorted by name. prefix is "" for a
// request and "res." for a reply. Meter readings become one field per measurand. A payload
// that is not a JSON object yields no fields.
func Flatten(action string, payload json.RawMessage, prefix string) []Field {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil
	}
	vals := map[string][]string{}
	if key := readingKeys[action]; key != "" && prefix == "" {
		if entries, ok := obj[key].([]any); ok {
			delete(obj, key)
			addReadings(vals, entries)
		}
	}
	walk(vals, prefix, obj)
	out := make([]Field, 0, len(vals))
	for name, vs := range vals {
		out = append(out, Field{Name: name, Value: strings.Join(vs, ", ")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func walk(vals map[string][]string, path string, v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			walk(vals, path+k+".", x)
		}
	case []any:
		base := strings.TrimSuffix(path, ".") + "[]."
		for _, x := range t {
			walk(vals, base, x)
		}
	case nil:
	default:
		name := strings.TrimSuffix(path, ".")
		vals[name] = append(vals[name], scalar(t))
	}
}

func scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	}
	b, _ := json.Marshal(v) // only scalars reach here; Marshal of a scalar cannot fail
	return string(b)
}

// addReadings names each sampledValue as "<measurand>[.<phase>] (<unit>)", converting
// Wh→kWh and W→kW. Readings are merged across meterValue entries, because some chargers
// send one sampledValue per entry; a reading repeated in a later entry replaces the earlier one.
func addReadings(vals map[string][]string, entries []any) {
	merged := map[string][]string{}
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		for name, v := range entryReadings(entry) {
			merged[name] = v
		}
	}
	for name, v := range merged {
		vals[name] = append(vals[name], v...)
	}
}

func entryReadings(entry map[string]any) map[string][]string {
	vals := map[string][]string{}
	samples, _ := entry["sampledValue"].([]any)
	for _, s := range samples {
		sv, ok := s.(map[string]any)
		if !ok {
			continue
		}
		measurand := str(sv["measurand"], "Energy.Active.Import.Register")
		if phase := str(sv["phase"], ""); phase != "" {
			measurand += "." + phase
		}
		// Some chargers send the value as a JSON number instead of the spec's string.
		raw := ""
		if v, ok := sv["value"]; ok && v != nil {
			raw = scalar(v)
		}
		value, unit := convert(raw, str(sv["unit"], "Wh"))
		name := measurand + " (" + unit + ")"
		vals[name] = append(vals[name], value)
	}
	return vals
}

func str(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func convert(value, unit string) (string, string) {
	to := map[string]string{"Wh": "kWh", "W": "kW"}[unit]
	if to == "" {
		return value, unit
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return value, unit
	}
	// Dividing by 1000 in binary floating point turns 16743.3 into 16.743299999999998, so
	// print with exactly three more decimals than the input had, then drop trailing zeros.
	if strings.ContainsAny(value, "eE") {
		return strconv.FormatFloat(f/1000, 'f', -1, 64), to
	}
	decimals := 0
	if i := strings.IndexByte(value, '.'); i >= 0 {
		decimals = len(value) - i - 1
	}
	s := strconv.FormatFloat(f/1000, 'f', decimals+3, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		s = "0"
	}
	return s, to
}
