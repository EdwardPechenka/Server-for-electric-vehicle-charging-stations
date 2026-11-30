package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Stats struct {
	Connected    atomic.Int64
	MeterSamples atomic.Int64
	CompletedTx  atomic.Int64
	Errors       atomic.Int64
}

func main() {
	baseURL := flag.String("url", "ws://localhost:8080/ocpp", "Base WebSocket URL of gateway-go")
	numStations := flag.Int("stations", 10, "Number of virtual EV stations")
	samples := flag.Int("samples", 5, "Number of MeterValues per session")
	interval := flag.Duration("interval", 2*time.Second, "Interval between MeterValues")
	ramp := flag.Duration("ramp", 50*time.Millisecond, "Delay between launching stations")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := StationConfig{
		BaseURL:  *baseURL,
		Samples:  *samples,
		Interval: *interval,
	}

	var (
		wg    sync.WaitGroup
		stats Stats
	)

	startedAt := time.Now()
	log.Printf("Launching %d virtual stations -> %s (samples=%d, interval=%s)",
		*numStations, *baseURL, *samples, *interval)

	for i := 1; i <= *numStations; i++ {
		if ctx.Err() != nil {
			break
		}

		stationID := fmt.Sprintf("SIM_%03d", i)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			RunStation(ctx, cfg, id, &stats)
		}(stationID)

		select {
		case <-ctx.Done():
		case <-time.After(*ramp):
		}
	}

	wg.Wait()
	log.Printf("--- Simulation finished in %s ---", time.Since(startedAt).Round(time.Millisecond))
	log.Printf("Connected: %d | MeterValues: %d | Completed Tx: %d | Errors: %d",
		stats.Connected.Load(),
		stats.MeterSamples.Load(),
		stats.CompletedTx.Load(),
		stats.Errors.Load(),
	)
}
