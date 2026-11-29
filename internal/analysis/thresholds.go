package analysis

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Thresholds are the rules' tunable limits. The 30 s no-reply limit is not here: it is part
// of pairing (timeline.UnansweredAfter) and already decides each row's status.
type Thresholds struct {
	SkewSeconds  float64 `json:"clockSkewSeconds"`
	GapFactor    float64 `json:"heartbeatGapFactor"`
	BootsPerHour int     `json:"bootsPerHour"` // more than this many fires
	StuckHours   float64 `json:"statusStuckHours"`
}

func DefaultThresholds() Thresholds {
	return Thresholds{SkewSeconds: 300, GapFactor: 3, BootsPerHour: 3, StuckHours: 6}
}

var thresholdKeys = map[string]bool{"clockSkewSeconds": true, "heartbeatGapFactor": true, "bootsPerHour": true, "statusStuckHours": true}

// LoadThresholds reads a JSON file that overrides some of the defaults. Unknown keys are
// returned as warnings; a value that is not positive is an error.
func LoadThresholds(path string) (Thresholds, []string, error) {
	th := DefaultThresholds()
	b, err := os.ReadFile(path)
	if err != nil {
		return th, nil, fmt.Errorf("read %s: %w", path, err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return th, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&th); err != nil {
		return th, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var warns []string
	for k := range keys {
		if !thresholdKeys[k] {
			warns = append(warns, fmt.Sprintf("%s: %q is not a rule threshold; ignored", path, k))
		}
	}
	sort.Strings(warns)
	if th.SkewSeconds <= 0 || th.GapFactor <= 0 || th.BootsPerHour <= 0 || th.StuckHours <= 0 {
		return th, warns, fmt.Errorf("%s: every threshold must be greater than 0", path)
	}
	return th, warns, nil
}
