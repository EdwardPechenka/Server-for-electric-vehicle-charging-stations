package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"ev-csms/gateway-go/internal/broker"
	"ev-csms/gateway-go/internal/ocpp"

	"github.com/gorilla/websocket"
)

// StartTransactionEvent дополняет запрос станции сгенерированным сервером transactionId
type StartTransactionEvent struct {
	TransactionID int    `json:"transactionId"`
	ConnectorID   int    `json:"connectorId"`
	IdTag         string `json:"idTag"`
	MeterStart    int    `json:"meterStart"`
	Timestamp     string `json:"timestamp"`
}

type Hub struct {
	mu       sync.RWMutex
	stations map[string]*websocket.Conn
	rdb      *broker.RedisBroker
}

func NewHub(rdb *broker.RedisBroker) *Hub {
	return &Hub{
		stations: make(map[string]*websocket.Conn),
		rdb:      rdb,
	}
}

func (h *Hub) Register(stationID string, conn *websocket.Conn) {
	h.mu.Lock()
	h.stations[stationID] = conn
	count := len(h.stations)
	h.mu.Unlock()

	log.Printf("[+] Station connected: %s (total online: %d)", stationID, count)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.rdb.PublishEvent(ctx, stationID, "StationConnected", map[string]any{"online": true}); err != nil {
		log.Printf("[%s] Redis publish error (StationConnected): %v", stationID, err)
	}
}

func (h *Hub) Unregister(stationID string) {
	h.mu.Lock()
	delete(h.stations, stationID)
	count := len(h.stations)
	h.mu.Unlock()

	log.Printf("[-] Station disconnected: %s (total online: %d)", stationID, count)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.rdb.PublishEvent(ctx, stationID, "StationDisconnected", map[string]any{"online": false}); err != nil {
		log.Printf("[%s] Redis publish error (StationDisconnected): %v", stationID, err)
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"ocpp1.6"},
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func main() {
	redisAddr := getEnv("REDIS_ADDR", "localhost:6379")
	port := getEnv("PORT", "8080")

	rdb, err := broker.NewRedisBroker(redisAddr)
	if err != nil {
		log.Fatalf("[!] Redis connection failed: %v", err)
	}
	defer rdb.Close()
	log.Printf("Connected to Redis at %s", redisAddr)

	hub := NewHub(rdb)
	mux := http.NewServeMux()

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

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				log.Printf("[!] Disconnection from %s: %v", stationID, err)
				break
			}

			log.Printf("[%s] -> %s", stationID, string(msg))
			handleMessage(stationID, conn, rdb, msg)
		}
	})

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	addr := ":" + port
	log.Printf("OCPP Gateway started on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func handleMessage(stationID string, conn *websocket.Conn, rdb *broker.RedisBroker, rawMsg []byte) {
	frame, err := ocpp.ParseCall(rawMsg)
	if err != nil {
		log.Printf("[%s] Error parsing frame: %v", stationID, err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var respPayload any

	switch frame.Action {
	case "BootNotification":
		var req ocpp.BootNotificationReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing BootNotification payload: %v", stationID, err)
			return
		}
		log.Printf("[%s] Registration: %s %s", stationID, req.ChargePointVendor, req.ChargePointModel)

		if err := rdb.PublishEvent(ctx, stationID, "BootNotification", req); err != nil {
			log.Printf("[%s] Redis publish error: %v", stationID, err)
		}

		respPayload = ocpp.BootNotificationResp{
			CurrentTime: time.Now().UTC().Format(time.RFC3339),
			Interval:    30,
			Status:      "Accepted",
		}

	case "Heartbeat":
		if err := rdb.PublishEvent(ctx, stationID, "Heartbeat", map[string]any{}); err != nil {
			log.Printf("[%s] Redis publish error: %v", stationID, err)
		}

		respPayload = ocpp.HeartbeatResp{
			CurrentTime: time.Now().UTC().Format(time.RFC3339),
		}

	case "StartTransaction":
		var req ocpp.StartTransactionReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing StartTransaction payload: %v", stationID, err)
			return
		}

		txID, err := rdb.NextTransactionID(ctx)
		if err != nil {
			log.Printf("[%s] Redis INCR error: %v", stationID, err)
			return
		}

		log.Printf("[%s] StartTransaction: connector=%d, idTag=%s, meterStart=%d -> txID=%d",
			stationID, req.ConnectorID, req.IdTag, req.MeterStart, txID)

		eventData := StartTransactionEvent{
			TransactionID: txID,
			ConnectorID:   req.ConnectorID,
			IdTag:         req.IdTag,
			MeterStart:    req.MeterStart,
			Timestamp:     req.Timestamp,
		}
		if err := rdb.PublishEvent(ctx, stationID, "StartTransaction", eventData); err != nil {
			log.Printf("[%s] Redis publish error: %v", stationID, err)
		}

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

		if err := rdb.PublishEvent(ctx, stationID, "MeterValues", req); err != nil {
			log.Printf("[%s] Redis publish error: %v", stationID, err)
		}

		respPayload = ocpp.MeterValuesResp{}

	case "StopTransaction":
		var req ocpp.StopTransactionReq
		if err := json.Unmarshal(frame.Payload, &req); err != nil {
			log.Printf("[%s] Error parsing StopTransaction payload: %v", stationID, err)
			return
		}
		log.Printf("[%s] StopTransaction: txID=%d, meterStop=%d, reason=%s",
			stationID, req.TransactionID, req.MeterStop, req.Reason)

		if err := rdb.PublishEvent(ctx, stationID, "StopTransaction", req); err != nil {
			log.Printf("[%s] Redis publish error: %v", stationID, err)
		}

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
