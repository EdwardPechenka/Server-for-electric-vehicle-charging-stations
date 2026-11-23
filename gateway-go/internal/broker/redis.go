package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const EventsChannel = "ocpp:events"

// EventEnvelope — единый формат события, который Go отправляет в Python через Redis
type EventEnvelope struct {
	Event     string `json:"event"`      // "BootNotification", "StartTransaction", "MeterValues", "StopTransaction", "StationConnected", "StationDisconnected"
	StationID string `json:"station_id"` // Например, "STATION_01"
	Timestamp string `json:"timestamp"`  // Время получения события на шлюзе (UTC RFC3339)
	Payload   any    `json:"payload"`    // Полезная нагрузка конкретного события
}

type RedisBroker struct {
	client *redis.Client
}

func NewRedisBroker(addr string) (*RedisBroker, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr: addr,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to connect to redis at %s: %w", addr, err)
	}

	return &RedisBroker{client: rdb}, nil
}

// NextTransactionID атомарно увеличивает счётчик в Redis (безопасно для нескольких реплик в K8s)
func (b *RedisBroker) NextTransactionID(ctx context.Context) (int, error) {
	id, err := b.client.Incr(ctx, "ocpp:tx_counter").Result()
	if err != nil {
		return 0, err
	}
	return int(id), nil
}

// PublishEvent сериализует событие в JSON и публикует в канал ocpp:events
func (b *RedisBroker) PublishEvent(ctx context.Context, stationID, eventType string, payload any) error {
	envelope := EventEnvelope{
		Event:     eventType,
		StationID: stationID,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Payload:   payload,
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal event %s: %w", eventType, err)
	}

	return b.client.Publish(ctx, EventsChannel, data).Err()
}

func (b *RedisBroker) Close() error {
	return b.client.Close()
}
