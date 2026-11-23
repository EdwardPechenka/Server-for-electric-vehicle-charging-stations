package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"ev-csms/gateway-go/internal/ocpp"

	"github.com/gorilla/websocket"
)

// Hub stores all active WebSocket connections from charging stations
type Hub struct {
	mu       sync.RWMutex
	stations map[string]*websocket.Conn
}

func NewHub() *Hub {
	return &Hub{
		stations: make(map[string]*websocket.Conn),
	}
}

func (h *Hub) Register(stationID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stations[stationID] = conn
	log.Printf("[+] Station connected: %s (total online: %d)", stationID, len(h.stations))
}

func (h *Hub) Unregister(stationID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.stations, stationID)
	log.Printf("[-] Station disconnected: %s (total online: %d)", stationID, len(h.stations))
}

// Setting HTTP -> WebSocket upgrade parameters
var upgrader = websocket.Upgrader{
	// Specify the OCPP 1.6 subprotocol in the Sec-WebSocket-Protocol header
	Subprotocols: []string{"ocpp1.6"},
	CheckOrigin: func(r *http.Request) bool {
		return true // In development, we allow any Origin
	},
}

var txCounter atomic.Int64

func main() {
	hub := NewHub()
	mux := http.NewServeMux()

	// Endpoint for connecting stations: ws://localhost:8080/ocpp/CP_001
	mux.HandleFunc("/ocpp/{station_id}", func(w http.ResponseWriter, r *http.Request) {
		stationID := r.PathValue("station_id")

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Printf("[!] Error upgrading WebSocket for %s: %v", stationID, err)
			return
		}
		defer conn.Close()

		hub.Register(stationID, conn)
		defer hub.Unregister(stationID)

		// Loop for reading messages from the specific station
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				log.Printf("[!] Disconnection from %s: %v", stationID, err)
				break
			}

			log.Printf("[%s] -> %s", stationID, string(msg))
			handleMessage(stationID, conn, msg)
		}
	})

	// Healthcheck endpoint (needed for Liveness/Readiness probes in Kubernetes)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	addr := ":8080"
	log.Printf("OCPP Gateway started on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

// Message routing for OCPP commands
func handleMessage(stationID string, conn *websocket.Conn, rawMsg []byte) {
	frame, err := ocpp.ParseCall(rawMsg)
	if err != nil {
		log.Printf("[%s] Error parsing frame: %v", stationID, err)
		return
	}

	var respPayload any

	switch frame.Action {
	case "BootNotification":
		var req ocpp.BootNotificationReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing BootNotification payload: %v", stationID, err)
			return
		}
		log.Printf("[%s] Registration: %s %s", stationID, req.ChargePointVendor, req.ChargePointModel)

		respPayload = ocpp.BootNotificationResp{
			CurrentTime: time.Now().UTC().Format(time.RFC3339),
			Interval:    30,
			Status:      "Accepted",
		}

	case "Heartbeat":
		respPayload = ocpp.HeartbeatResp{
			CurrentTime: time.Now().UTC().Format(time.RFC3339),
		}

	case "StartTransaction":
		var req ocpp.StartTransactionReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing StartTransaction payload: %v", stationID, err)
			return
		}
		txID := int(txCounter.Add(1))
		log.Printf("[%s] StartTransaction: connector=%d, idTag=%s, meterStart=%d -> txID=%d",
			stationID, req.ConnectorID, req.IdTag, req.MeterStart, txID)

		respPayload = ocpp.StartTransactionResp{
			TransactionID: txID,
			IdTagInfo: ocpp.IdTagInfo{
				Status: "Accepted",
			},
		}

	case "MeterValues":
		var req ocpp.MeterValuesReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing MeterValues payload: %v", stationID, err)
			return
		}
		log.Printf("[%s] MeterValues received: connector=%d, txID=%d, values=%d",
			stationID, req.ConnectorID, req.TransactionID, len(req.MeterValue))

		respPayload = ocpp.MeterValuesResp{}

	case "StopTransaction":
		var req ocpp.StopTransactionReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing StopTransaction payload: %v", stationID, err)
			return
		}
		log.Printf("[%s] StopTransaction: txID=%d, meterStop=%d, reason=%s",
			stationID, req.TransactionID, req.MeterStop, req.Reason)

		respPayload = ocpp.StopTransactionResp{
			IdTagInfo: &ocpp.IdTagInfo{
				Status: "Accepted",
			},
		}

	default:
		log.Printf("[%s] Unknown command: %s", stationID, frame.Action)
		return
	}

	respBytes, err := ocpp.BuildCallResult(frame.UniqueID, respPayload)
	if err != nil {
		log.Printf("[%s] Error serializing response: %v", stationID, err)
		return
	}

	if err := conn.WriteMessage(websocket.TextMessage, respBytes); err != nil {
		log.Printf("[%s] Error sending response: %v", stationID, err)
		return
	}
	log.Printf("[%s] <- %s", stationID, string(respBytes))
}
