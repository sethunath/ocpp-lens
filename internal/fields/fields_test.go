package fields

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func asMap(fs []Field) map[string]string {
	m := map[string]string{}
	for _, f := range fs {
		m[f.Name] = f.Value
	}
	return m
}

func TestFlattenNested(t *testing.T) {
	m := asMap(Flatten("StartTransaction", json.RawMessage(`{"connectorId":1,"idTagInfo":{"status":"Accepted"}}`), "res."))
	if m["res.connectorId"] != "1" || m["res.idTagInfo.status"] != "Accepted" || len(m) != 2 {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenSorted(t *testing.T) {
	fs := Flatten("X", json.RawMessage(`{"b":1,"a":2}`), "")
	if len(fs) != 2 || fs[0].Name != "a" || fs[1].Name != "b" {
		t.Fatalf("got %v", fs)
	}
}

func TestFlattenArraysCollapse(t *testing.T) {
	m := asMap(Flatten("X", json.RawMessage(`{"a":[{"b":1},{"b":2}]}`), ""))
	if m["a[].b"] != "1, 2" || len(m) != 1 {
		t.Fatalf("got %v", m)
	}
}

const meterValues = `{"connectorId":1,"transactionId":5,"meterValue":[{"timestamp":"2026-11-07T18:53:00Z","sampledValue":[
 {"value":"31271530","measurand":"Energy.Active.Import.Register","unit":"Wh"},
 {"value":"7200","measurand":"Power.Active.Import","unit":"W"},
 {"value":"55","measurand":"SoC","unit":"Percent"},
 {"value":"32","measurand":"Current.Import","phase":"L1","unit":"A"}]}]}`

func TestFlattenMeterValues(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(meterValues), ""))
	want := map[string]string{
		"Energy.Active.Import.Register (kWh)": "31271.53",
		"Power.Active.Import (kW)":            "7.2",
		"SoC (Percent)":                       "55",
		"Current.Import.L1 (A)":               "32",
		"connectorId":                         "1",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, m[k], v, m)
		}
	}
	for k := range m {
		if strings.HasPrefix(k, "meterValue") {
			t.Errorf("raw reading path %q should be replaced by named fields", k)
		}
	}
}

func TestFlattenMeterValuesDefaults(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[{"timestamp":"x","sampledValue":[{"value":"5000"}]}]}`), ""))
	if m["Energy.Active.Import.Register (kWh)"] != "5" {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenMeterValuesLastEntryWins(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[
 {"timestamp":"a","sampledValue":[{"value":"1000","unit":"Wh"}]},
 {"timestamp":"b","sampledValue":[{"value":"2000","unit":"Wh"}]}]}`), ""))
	if m["Energy.Active.Import.Register (kWh)"] != "2" {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenStopTransactionReadings(t *testing.T) {
	m := asMap(Flatten("StopTransaction", json.RawMessage(`{"transactionId":5,"meterStop":5000,"reason":"Remote","transactionData":[{"timestamp":"x","sampledValue":[{"value":"5000","unit":"Wh"}]}]}`), ""))
	if m["Energy.Active.Import.Register (kWh)"] != "5" || m["meterStop"] != "5000" || m["reason"] != "Remote" {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenNonNumericReading(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[{"timestamp":"x","sampledValue":[{"value":"n/a","unit":"Wh"}]}]}`), ""))
	if m["Energy.Active.Import.Register (Wh)"] != "n/a" {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenNonObject(t *testing.T) {
	for _, in := range []string{`null`, `[]`, `"x"`, ``} {
		if fs := Flatten("MeterValues", json.RawMessage(in), ""); fs != nil {
			t.Errorf("%q: got %v", in, fs)
		}
	}
}

func TestBuiltInLists(t *testing.T) {
	d := BuiltIn()
	if !reflect.DeepEqual(d["StatusNotification"], []string{"connectorId", "status", "errorCode", "vendorErrorCode"}) {
		t.Fatalf("StatusNotification %v", d["StatusNotification"])
	}
	if len(d["Heartbeat"]) != 0 {
		t.Fatalf("Heartbeat %v", d["Heartbeat"])
	}
	d["StatusNotification"][0] = "mutated"
	if BuiltIn()["StatusNotification"][0] != "connectorId" {
		t.Fatal("BuiltIn must return a fresh copy")
	}
}

func TestLoadOverrides(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "fields.json")
	if err := os.WriteFile(good, []byte(`{"MeterValues":["connectorId","Current.Import (A)"],"VendorX":["foo"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d, warns, err := Load(good)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d["MeterValues"], []string{"connectorId", "Current.Import (A)"}) || len(d["StatusNotification"]) != 4 || d["VendorX"][0] != "foo" {
		t.Fatalf("defaults %v", d)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "VendorX") {
		t.Fatalf("warnings %v", warns)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"MeterValues":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("err %v", err)
	}
}

func TestFlattenNumericReading(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[{"timestamp":"x","sampledValue":[{"value":5000}]}]}`), ""))
	if m["Energy.Active.Import.Register (kWh)"] != "5" {
		t.Fatalf("got %v", m)
	}
}

func TestFlattenConvertNoFloatNoise(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[{"timestamp":"x","sampledValue":[
 {"value":"16743.3","measurand":"Power.Active.Import","unit":"W"},
 {"value":"0.1","unit":"Wh"}]}]}`), ""))
	if m["Power.Active.Import (kW)"] != "16.7433" || m["Energy.Active.Import.Register (kWh)"] != "0.0001" {
		t.Fatalf("got %v", m)
	}
}

// Some chargers send one sampledValue per meterValue entry, all with the same timestamp.
func TestFlattenMeterValuesSplitAcrossEntries(t *testing.T) {
	m := asMap(Flatten("MeterValues", json.RawMessage(`{"connectorId":1,"meterValue":[
 {"timestamp":"a","sampledValue":[{"value":"31271530","measurand":"Energy.Active.Import.Register","unit":"Wh"}]},
 {"timestamp":"a","sampledValue":[{"value":"55","measurand":"SoC","unit":"Percent"}]},
 {"timestamp":"a","sampledValue":[{"value":"30.8","measurand":"Temperature","unit":"Celsius"}]}]}`), ""))
	if m["Energy.Active.Import.Register (kWh)"] != "31271.53" || m["SoC (Percent)"] != "55" || m["Temperature (Celsius)"] != "30.8" {
		t.Fatalf("got %v", m)
	}
}
