package ocpp

import (
	"encoding/json"
	"fmt"
)

// Type codes for OCPP messages, as defined in the OCPP 2.0.1 specification.
const (
	MessageTypeCall       = 2 // Request (station -> server or server -> station)
	MessageTypeCallResult = 3 // Successful response
	MessageTypeCallError  = 4 // Processing error
)

type CallFrame struct {
	UniqueID string
	Action   string
	Payload  json.RawMessage
}

func ParseCall(data []byte) (*CallFrame, error) {
	// Read the array as a set of raw JSON elements
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid JSON array: %w", err)
	}

	if len(raw) < 4 {
		return nil, fmt.Errorf("frame too short: expected 4 elements, got %d", len(raw))
	}

	var msgType int
	if err := json.Unmarshal(raw[0], &msgType); err != nil {
		return nil, fmt.Errorf("invalid message type: %w", err)
	}
	if msgType != MessageTypeCall {
		return nil, fmt.Errorf("unsupported message type: %d", msgType)
	}

	var uniqueID, action string
	if err := json.Unmarshal(raw[1], &uniqueID); err != nil {
		return nil, fmt.Errorf("invalid uniqueId: %w", err)
	}
	if err := json.Unmarshal(raw[2], &action); err != nil {
		return nil, fmt.Errorf("invalid action: %w", err)
	}

	return &CallFrame{
		UniqueID: uniqueID,
		Action:   action,
		Payload:  raw[3],
	}, nil
}

// BuildCallResult collects the components into a CallResult frame [3, uniqueID, payload]
func BuildCallResult(uniqueID string, payload interface{}) ([]byte, error) {
	frame := []any{MessageTypeCallResult, uniqueID, payload}
	return json.Marshal(frame)
}

// --- Payload basic structure (for example BootNotification and Heartbeat) ---

type BootNotificationReq struct {
	ChargePointVendor string `json:"chargePointVendor"`
	ChargePointModel  string `json:"chargePointModel"`
}

type BootNotificationResp struct {
	CurrentTime string `json:"currentTime"` // ISO-8601 (RFC3339)
	Interval    int    `json:"interval"`    // How often the station should send Heartbeat (seconds)
	Status      string `json:"status"`      // "Accepted", "Pending", "Rejected"
}

type HeartbeatResp struct {
	CurrentTime string `json:"currentTime"` // ISO-8601 (RFC3339)
}

type IdTagInfo struct {
	Status string `json:"status"` // "Accepted", "Blocked", "Expired", "Invalid"
}

// --- StartTransaction ---

type StartTransactionReq struct {
	ConnectorID int    `json:"connectorId"`
	IdTag       string `json:"idTag"`
	MeterStart  int    `json:"meterStart"` // Начальные показания счётчика (Вт·ч)
	Timestamp   string `json:"timestamp"`
}

type StartTransactionResp struct {
	TransactionID int       `json:"transactionId"`
	IdTagInfo     IdTagInfo `json:"idTagInfo"`
}

// --- MeterValues ---

type SampledValue struct {
	Value     string `json:"value"`
	Measurand string `json:"measurand,omitempty"` // Напр. "Energy.Active.Import.Register", "Power.Active.Import"
	Unit      string `json:"unit,omitempty"`      // "Wh", "W", "A", "V"
}

type MeterValue struct {
	Timestamp    string         `json:"timestamp"`
	SampledValue []SampledValue `json:"sampledValue"`
}

type MeterValuesReq struct {
	ConnectorID   int          `json:"connectorId"`
	TransactionID int          `json:"transactionId,omitempty"`
	MeterValue    []MeterValue `json:"meterValue"`
}

// По спецификации OCPP 1.6J ответ на MeterValues — пустой JSON-объект {}
type MeterValuesResp struct{}

// --- StopTransaction ---

type StopTransactionReq struct {
	TransactionID int    `json:"transactionId"`
	IdTag         string `json:"idTag,omitempty"`
	MeterStop     int    `json:"meterStop"`
	Timestamp     string `json:"timestamp"`
	Reason        string `json:"reason,omitempty"` // "Local", "Remote", "EVDisconnected" и др.
}

type StopTransactionResp struct {
	// В OCPP 1.6J поле опциональное, поэтому указатель + omitempty — отличное решение
	IdTagInfo *IdTagInfo `json:"idTagInfo,omitempty"`
}
