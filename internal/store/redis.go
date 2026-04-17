package store

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/redis/go-redis/v9"
)

// RedisEventStore implements EventStore using Redis Streams.
type RedisEventStore struct {
	client *redis.Client
	stream string // Redis stream name, e.g., "rhcode:events"
}

// RedisConfig holds Redis connection configuration.
type RedisConfig struct {
	Addr     string // host:port, e.g., "localhost:6379"
	Password string
	DB       int
	Stream   string // stream name, defaults to "rhcode:events"
}

// NewRedisEventStore creates a new Redis Streams event store.
func NewRedisEventStore(cfg RedisConfig) (*RedisEventStore, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	// Verify connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, fmt.Errorf("failed to connect to Redis at %s: %w", cfg.Addr, err)
	}

	stream := cfg.Stream
	if stream == "" {
		stream = "rhcode:events"
	}

	log.Printf("[RedisEventStore] Connected to Redis at %s, stream: %s", cfg.Addr, stream)

	return &RedisEventStore{
		client: client,
		stream: stream,
	}, nil
}

// Close closes the Redis connection.
func (r *RedisEventStore) Close() error {
	return r.client.Close()
}

// SaveEvent persists an event to the Redis stream using XADD.
func (r *RedisEventStore) SaveEvent(e *core.Event) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	data, err := json.Marshal(map[string]interface{}{
		"id":         e.ID,
		"type":       string(e.Type),
		"session_id": e.SessionID,
		"data":       e.Data,
		"timestamp":  e.Timestamp,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal event: %w", err)
	}

	// XADD with MAXLEN to cap stream size (keeps last 10000 events)
	_, err = r.client.XAdd(ctx, &redis.XAddArgs{
		Stream: r.stream,
		MaxLen: 10000,
		Approx: true, // use ~ for performance
		Values: map[string]interface{}{
			"event": string(data),
		},
	}).Result()

	return err
}

// ListEvents retrieves the most recent events from the Redis stream using XREVRANGE.
func (r *RedisEventStore) ListEvents(limit int) ([]*core.Event, error) {
	if limit <= 0 {
		limit = 100
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// XREVRANGE to get latest events (newest first)
	results, err := r.client.XRevRangeN(ctx, r.stream, "+", "-", int64(limit)).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to read from stream: %w", err)
	}

	var events []*core.Event
	for _, msg := range results {
		eventJSON, ok := msg.Values["event"].(string)
		if !ok {
			continue
		}

		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(eventJSON), &raw); err != nil {
			continue
		}

		e := &core.Event{}
		if id, ok := raw["id"].(string); ok {
			e.ID = id
		}
		if typ, ok := raw["type"].(string); ok {
			e.Type = core.EventType(typ)
		}
		if sid, ok := raw["session_id"].(string); ok {
			e.SessionID = sid
		}
		e.Data = raw["data"]
		if ts, ok := raw["timestamp"].(float64); ok {
			e.Timestamp = int64(ts)
		}

		events = append(events, e)
	}

	return events, nil
}
