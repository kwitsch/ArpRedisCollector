// Package store writes the ARP table to Redis.
//
// The format is shared with https://github.com/kwitsch/TinyMacDns: the key is
// the hardware address in lower case with colons, without a prefix, for example
// 1a:2b:3c:4d:2a:4b. The value is the IPv4 address as text, for example
// 192.168.0.10. A key expires when its host is no longer seen.
package store

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kwitsch/ArpRedisCollector/internal/config"
)

// timeout limits one connection attempt and one write.
const timeout = 10 * time.Second

// Store writes to Redis.
type Store struct {
	client *redis.Client
}

// Connect waits until the server answers, at most for the configured number of attempts.
func Connect(ctx context.Context, cfg config.Redis) (*Store, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Address,
		Username: cfg.Username,
		Password: cfg.Password,
		DB:       cfg.Database,
	})

	for attempt := 1; ; attempt++ {
		err := ping(ctx, client)
		if err == nil {
			return &Store{client: client}, nil
		}

		if attempt >= cfg.Attempts || ctx.Err() != nil {
			_ = client.Close()

			return nil, fmt.Errorf("connect to redis: %w", err)
		}

		slog.Warn("redis is not available", "attempt", attempt, "error", err)

		select {
		case <-ctx.Done():
		case <-time.After(cfg.Cooldown):
		}
	}
}

func ping(ctx context.Context, client *redis.Client) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	return client.Ping(ctx).Err()
}

// Publish stores the IPv4 address of a hardware address. A ttl of 0 means that the entry does not expire.
func (s *Store) Publish(ctx context.Context, mac net.HardwareAddr, addr netip.Addr, ttl time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := s.client.Set(ctx, mac.String(), addr.String(), ttl).Err(); err != nil {
		return fmt.Errorf("store %s in redis: %w", mac, err)
	}

	return nil
}

// Close closes the connections to the server.
func (s *Store) Close() error {
	return s.client.Close()
}
