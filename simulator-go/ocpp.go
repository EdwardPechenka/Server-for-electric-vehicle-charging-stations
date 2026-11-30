package main

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/gorilla/websocket"
)

const ioTimeout = 5 * time.Second

// OCPPClient wraps a single WebSocket connection for a specific station.
type OCPPClient struct {
	stationID string
	conn      *websocket.Conn
	seq       int
}

func DialStation(baseURL, stationID string) (*OCPPClient, error) {
	url := fmt.Sprintf("%s/%s", baseURL, stationID)
	dialer := websocket.Dialer{
		HandshakeTimeout: ioTimeout,
		Subprotocols:     []string{"ocpp1.6"},
	}

	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", url, err)
	}

	return &OCPPClient{
		stationID: stationID,
		conn:      conn,
	}, nil
}

func (c *OCPPClient) Close() error {
	// Correctly send Close frame to ensure gateway-go registers StationDisconnected
	_ = c.conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, "simulation done"),
		time.Now().Add(time.Second),
	)
	return c.conn.Close()
}

// Call sends OCPP CALL [2, msgID, action, payload] and waits for CALLRESULT [3, msgID, resp].
func (c *OCPPClient) Call(action string, payload any) (json.RawMessage, error) {
	c.seq++
	msgID := fmt.Sprintf("%s-%d", c.stationID, c.seq)

	// Format OCPP-J: [MessageTypeId(2=Call), UniqueId, Action, Payload]
	frame := []any{2, msgID, action, payload}

	_ = c.conn.SetWriteDeadline(time.Now().Add(ioTimeout))
	if err := c.conn.WriteJSON(frame); err != nil {
		return nil, fmt.Errorf("write %s: %w", action, err)
	}

	_ = c.conn.SetReadDeadline(time.Now().Add(ioTimeout))
	var rawResp []json.RawMessage
	if err := c.conn.ReadJSON(&rawResp); err != nil {
		return nil, fmt.Errorf("read %s response: %w", action, err)
	}

	if len(rawResp) < 3 {
		return nil, fmt.Errorf("invalid OCPP response for %s: %v", action, rawResp)
	}

	var msgType int
	if err := json.Unmarshal(rawResp[0], &msgType); err != nil || msgType != 3 {
		return nil, fmt.Errorf("unexpected message type %d for %s", msgType, action)
	}

	return rawResp[2], nil
}
