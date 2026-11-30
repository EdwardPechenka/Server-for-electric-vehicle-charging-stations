package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"time"
)

type StationConfig struct {
	BaseURL  string
	Samples  int
	Interval time.Duration
}

type startTxResp struct {
	TransactionID int `json:"transactionId"`
}

func RunStation(ctx context.Context, cfg StationConfig, stationID string, stats *Stats) {
	client, err := DialStation(cfg.BaseURL, stationID)
	if err != nil {
		log.Printf("[%s] connect error: %v", stationID, err)
		stats.Errors.Add(1)
		return
	}
	defer client.Close()
	stats.Connected.Add(1)

	// 1. BootNotification
	bootPayload := map[string]any{
		"chargePointVendor": "SimVendor",
		"chargePointModel":  "EV-Sim-100",
	}
	if _, err := client.Call("BootNotification", bootPayload); err != nil {
		log.Printf("[%s] BootNotification error: %v", stationID, err)
		stats.Errors.Add(1)
		return
	}

	// 2. StartTransaction
	meterWh := 1000 + rand.Intn(500)
	startPayload := map[string]any{
		"connectorId": 1,
		"idTag":       fmt.Sprintf("RFID_%s", stationID),
		"meterStart":  meterWh,
		"timestamp":   time.Now().UTC().Format(time.RFC3339),
	}

	rawResp, err := client.Call("StartTransaction", startPayload)
	if err != nil {
		log.Printf("[%s] StartTransaction error: %v", stationID, err)
		stats.Errors.Add(1)
		return
	}

	var tx startTxResp
	if err := json.Unmarshal(rawResp, &tx); err != nil {
		log.Printf("[%s] parse transactionId error: %v", stationID, err)
		stats.Errors.Add(1)
		return
	}
	log.Printf("[%s] started tx=%d (meterStart=%d Wh)", stationID, tx.TransactionID, meterWh)

	// 3. MeterValues
	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()

	for i := 0; i < cfg.Samples; i++ {
		select {
		case <-ctx.Done():
			log.Printf("[%s] interrupted, stopping early", stationID)
			return
		case <-ticker.C:
			meterWh += 150 + rand.Intn(250)

			meterPayload := map[string]any{
				"connectorId":   1,
				"transactionId": tx.TransactionID,
				"meterValue": []map[string]any{
					{
						"timestamp": time.Now().UTC().Format(time.RFC3339),
						"sampledValue": []map[string]any{
							{
								"value": fmt.Sprintf("%d", meterWh),
								"unit":  "Wh",
							},
						},
					},
				},
			}

			if _, err := client.Call("MeterValues", meterPayload); err != nil {
				log.Printf("[%s] MeterValues error: %v", stationID, err)
				stats.Errors.Add(1)
				return
			}
			stats.MeterSamples.Add(1)

		}
	}

	stopPayload := map[string]any{
		"transactionId": tx.TransactionID,
		"meterStop":     meterWh,
		"timestamp":     time.Now().UTC().Format(time.RFC3339),
		"reason":        "Local",
	}

	if _, err := client.Call("StopTransaction", stopPayload); err != nil {
		log.Printf("[%s] StopTransaction error: %v", stationID, err)
		stats.Errors.Add(1)
		return
	}
	stats.CompletedTx.Add(1)
	log.Printf("[%s] stopped tx=%d (meterStop=%d Wh)", stationID, tx.TransactionID, meterWh)
}
