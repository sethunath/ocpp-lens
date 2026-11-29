// Package ocpp holds the internal message format every reader produces.
package ocpp

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Kind is the OCPP-J message type id: the first element of the frame.
type Kind int

const (
	KindCall   Kind = 2
	KindResult Kind = 3
	KindError  Kind = 4
)

type Direction string

const (
	ChargerToCSMS Direction = "charger_to_csms"
	CSMSToCharger Direction = "csms_to_charger"
)

// Opposite returns the direction a reply to a message in d travels.
func (d Direction) Opposite() Direction {
	if d == ChargerToCSMS {
		return CSMSToCharger
	}
	return ChargerToCSMS
}

type Message struct {
	Seq        int64           `json:"seq"`
	Station    string          `json:"station"`
	ReceivedAt time.Time       `json:"receivedAt"`
	Direction  Direction       `json:"direction"`
	Kind       Kind            `json:"kind"`
	MessageID  string          `json:"messageId"`
	Action     string          `json:"action,omitempty"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	ErrorCode  string          `json:"errorCode,omitempty"`
	ErrorDesc  string          `json:"errorDescription,omitempty"`
}

// Origin values as CitrineOS stores them in OCPPMessages.origin.
const (
	originCharger = "cs"
	originCSMS    = "csms"
)

func DirectionFromOrigin(origin string) (Direction, error) {
	switch origin {
	case originCharger:
		return ChargerToCSMS, nil
	case originCSMS:
		return CSMSToCharger, nil
	}
	return "", fmt.Errorf("unknown origin %q", origin)
}

// ParseFrame decodes an OCPP-J frame. Exports (Athena, CSV) often store the frame as a
// JSON string rather than an array, so a string is unwrapped first.
func ParseFrame(frame json.RawMessage) (Message, error) {
	var m Message
	var s string
	if json.Unmarshal(frame, &s) == nil {
		frame = json.RawMessage(s)
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(frame, &parts); err != nil {
		return m, fmt.Errorf("frame is not a JSON array: %w", err)
	}
	if len(parts) < 3 {
		return m, errors.New("frame has fewer than 3 elements")
	}
	if err := json.Unmarshal(parts[0], &m.Kind); err != nil {
		return m, fmt.Errorf("frame type id: %w", err)
	}
	if err := json.Unmarshal(parts[1], &m.MessageID); err != nil {
		return m, fmt.Errorf("frame message id: %w", err)
	}
	switch m.Kind {
	case KindCall:
		if len(parts) != 4 {
			return m, errors.New("CALL frame must have 4 elements")
		}
		if err := json.Unmarshal(parts[2], &m.Action); err != nil {
			return m, fmt.Errorf("CALL action: %w", err)
		}
		m.Payload = parts[3]
	case KindResult:
		m.Payload = parts[2]
	case KindError:
		if len(parts) < 4 {
			return m, errors.New("CALLERROR frame must have at least 4 elements")
		}
		if err := json.Unmarshal(parts[2], &m.ErrorCode); err != nil {
			return m, fmt.Errorf("CALLERROR code: %w", err)
		}
		if err := json.Unmarshal(parts[3], &m.ErrorDesc); err != nil {
			return m, fmt.Errorf("CALLERROR description: %w", err)
		}
		if len(parts) > 4 {
			m.Payload = parts[4]
		}
	default:
		return m, fmt.Errorf("unknown message type id %d", m.Kind)
	}
	return m, nil
}
