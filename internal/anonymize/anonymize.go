// Package anonymize scrubs personal data from .jsonl message rows before they are shared.
package anonymize

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Scrubber rewrites one row at a time. Salt keeps the tag hashes from being reversed by
// hashing a list of known card numbers; Station, when set, replaces stationId.
type Scrubber struct {
	Salt    string
	Station string
}

var hashedKeys = map[string]bool{"idTag": true, "parentIdTag": true, "idToken": true}

var redactedKeys = map[string]bool{
	"chargePointSerialNumber": true,
	"chargeBoxSerialNumber":   true,
	"meterSerialNumber":       true,
	"iccid":                   true,
	"imsi":                    true,
}

func (s Scrubber) Line(line []byte) ([]byte, error) {
	var rw map[string]json.RawMessage
	if err := json.Unmarshal(line, &rw); err != nil {
		return nil, fmt.Errorf("row: %w", err)
	}
	frame, err := s.frame(rw["message"])
	if err != nil {
		return nil, err
	}
	rw["message"] = frame
	if s.Station != "" {
		if rw["stationId"], err = encode(s.Station); err != nil {
			return nil, err
		}
	}
	return encode(rw)
}

func (s Scrubber) frame(raw json.RawMessage) (json.RawMessage, error) {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		raw = json.RawMessage(str)
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil || len(parts) < 3 {
		return nil, fmt.Errorf("message is not an OCPP frame: %s", raw)
	}
	var kind int
	if err := json.Unmarshal(parts[0], &kind); err != nil {
		return nil, fmt.Errorf("frame type id: %w", err)
	}
	idx := map[int]int{2: 3, 3: 2, 4: 4}[kind]
	if idx == 0 || idx >= len(parts) {
		return encode(parts)
	}
	var action string
	if kind == 2 {
		if err := json.Unmarshal(parts[2], &action); err != nil {
			return nil, fmt.Errorf("frame action: %w", err)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(parts[idx]))
	dec.UseNumber() // keep meter readings byte-exact
	var payload any
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("payload: %w", err)
	}
	payload = s.walk(payload)
	if obj, ok := payload.(map[string]any); ok && action == "DataTransfer" {
		if _, has := obj["data"]; has {
			obj["data"] = "REDACTED"
		}
	}
	p, err := encode(payload)
	if err != nil {
		return nil, err
	}
	parts[idx] = p
	return encode(parts)
}

func (s Scrubber) walk(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			str, isStr := val.(string)
			switch {
			case hashedKeys[k] && isStr:
				t[k] = s.tag(str)
			case redactedKeys[k]:
				t[k] = "REDACTED"
			default:
				t[k] = s.walk(val)
			}
		}
	case []any:
		for i := range t {
			t[i] = s.walk(t[i])
		}
	}
	return v
}

func (s Scrubber) tag(v string) string {
	sum := sha256.Sum256([]byte(s.Salt + v))
	return "TAG-" + hex.EncodeToString(sum[:])[:6]
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}
