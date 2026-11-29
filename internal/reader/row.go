package reader

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

// Row is one CitrineOS OCPPMessages row, as every backend reads it.
type Row struct {
	ID        *int64
	StationID string
	Origin    string
	Protocol  string
	Message   json.RawMessage // the OCPP-J frame: an array, or a string holding one
	Timestamp time.Time
}

// FromRow checks a row and turns it into a message. ReceivedAt is in UTC, so every backend
// reports the same instant the same way whatever zone its driver returns.
func FromRow(r Row) (ocpp.Message, error) {
	if r.Protocol != "ocpp1.6" {
		return ocpp.Message{}, fmt.Errorf("protocol %q is not supported (only ocpp1.6)", r.Protocol)
	}
	if r.StationID == "" {
		return ocpp.Message{}, errors.New("missing stationId")
	}
	dir, err := ocpp.DirectionFromOrigin(r.Origin)
	if err != nil {
		return ocpp.Message{}, err
	}
	m, err := ocpp.ParseFrame(r.Message)
	if err != nil {
		return ocpp.Message{}, err
	}
	m.Station = r.StationID
	m.ReceivedAt = r.Timestamp.UTC()
	m.Direction = dir
	if r.ID != nil {
		m.Seq = *r.ID
	}
	return m, nil
}

// ParseRowJSON reads a row in the JSON form used by .jsonl files and the REST contract.
func ParseRowJSON(b []byte) (Row, error) {
	var rw struct {
		ID        *int64          `json:"id"`
		StationID string          `json:"stationId"`
		Origin    string          `json:"origin"`
		Protocol  string          `json:"protocol"`
		Message   json.RawMessage `json:"message"`
		Timestamp string          `json:"timestamp"`
	}
	if err := json.Unmarshal(b, &rw); err != nil {
		return Row{}, fmt.Errorf("invalid JSON: %w", err)
	}
	r := Row{ID: rw.ID, StationID: rw.StationID, Origin: rw.Origin, Protocol: rw.Protocol, Message: rw.Message}
	// Protocol is checked first so a 2.0.1 row reports its protocol, not its timestamp.
	if r.Protocol != "ocpp1.6" {
		return r, nil
	}
	ts, err := time.Parse(time.RFC3339Nano, rw.Timestamp)
	if err != nil {
		return Row{}, fmt.Errorf("timestamp %q must be RFC 3339 with a UTC offset (e.g. Z or +05:30)", rw.Timestamp)
	}
	r.Timestamp = ts
	return r, nil
}
