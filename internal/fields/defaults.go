package fields

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Defaults maps an action to the field names shown on its rows, in display order.
type Defaults map[string][]string

func BuiltIn() Defaults {
	return Defaults{
		"MeterValues":            {"connectorId", "Energy.Active.Import.Register (kWh)", "Power.Active.Import (kW)", "SoC (Percent)"},
		"BootNotification":       {"chargePointVendor", "chargePointModel", "firmwareVersion", "res.status", "res.interval"},
		"StatusNotification":     {"connectorId", "status", "errorCode", "vendorErrorCode"},
		"StartTransaction":       {"connectorId", "idTag", "meterStart", "res.idTagInfo.status", "res.transactionId"},
		"StopTransaction":        {"transactionId", "meterStop", "reason", "res.idTagInfo.status"},
		"Authorize":              {"idTag", "res.idTagInfo.status"},
		"RemoteStartTransaction": {"connectorId", "idTag", "res.status"},
		"RemoteStopTransaction":  {"transactionId", "res.status"},
		"DataTransfer":           {"vendorId", "messageId", "res.status"},
		"Heartbeat":              {},
	}
}

var actions16 = map[string]bool{
	"Authorize": true, "BootNotification": true, "CancelReservation": true, "ChangeAvailability": true,
	"ChangeConfiguration": true, "ClearCache": true, "ClearChargingProfile": true, "DataTransfer": true,
	"DiagnosticsStatusNotification": true, "FirmwareStatusNotification": true, "GetCompositeSchedule": true,
	"GetConfiguration": true, "GetDiagnostics": true, "GetLocalListVersion": true, "Heartbeat": true,
	"MeterValues": true, "RemoteStartTransaction": true, "RemoteStopTransaction": true, "ReserveNow": true,
	"Reset": true, "SendLocalList": true, "SetChargingProfile": true, "StartTransaction": true,
	"StatusNotification": true, "StopTransaction": true, "TriggerMessage": true, "UnlockConnector": true,
	"UpdateFirmware": true,
}

// Load returns the built-in defaults with each action in the JSON file replacing its list.
// Actions that are not OCPP 1.6 actions are kept (they may be vendor messages) and reported
// as warnings.
func Load(path string) (Defaults, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file Defaults
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	d := BuiltIn()
	var warns []string
	for action, list := range file {
		if !actions16[action] {
			warns = append(warns, fmt.Sprintf("%s: %q is not an OCPP 1.6 action; kept", path, action))
		}
		d[action] = list
	}
	sort.Strings(warns)
	return d, warns, nil
}
