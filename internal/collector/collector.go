// Package collector asks every host of the local networks for its hardware address and publishes the answers.
package collector

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"github.com/kwitsch/ArpRedisCollector/internal/arp"
	"github.com/kwitsch/ArpRedisCollector/internal/config"
	"github.com/kwitsch/ArpRedisCollector/internal/network"
)

// Resolver finds the hardware address of a host. It returns arp.ErrNoReply when there is no such host.
type Resolver interface {
	Resolve(addr netip.Addr, timeout time.Duration) (net.HardwareAddr, error)
}

// Publisher stores an entry of the ARP table. A ttl of 0 means that it does not expire.
type Publisher interface {
	Publish(ctx context.Context, mac net.HardwareAddr, addr netip.Addr, ttl time.Duration) error
}

// Target is a network and the resolver that is connected to it.
type Target struct {
	Network  network.Network
	Resolver Resolver
}

// Collector sweeps the networks at a fixed interval.
type Collector struct {
	cfg       config.ARP
	targets   []Target
	publisher Publisher
	ttl       time.Duration
}

// New returns a collector for the networks.
func New(cfg config.ARP, targets []Target, publisher Publisher) *Collector {
	return &Collector{cfg: cfg, targets: targets, publisher: publisher, ttl: ttl(cfg, targets)}
}

// ttl returns the lifetime of the entries: ten intervals. A sweep of a large
// network can take longer than that, so it is at least two complete rounds.
func ttl(cfg config.ARP, targets []Target) time.Duration {
	if cfg.StaticTable {
		return 0
	}

	round := cfg.Interval
	for _, t := range targets {
		round += time.Duration(t.Network.Size()) * cfg.Timeout
	}

	return max(10*cfg.Interval, 2*round)
}

// Run sweeps the networks until ctx is done, with a pause of one interval after each sweep.
func (c *Collector) Run(ctx context.Context) {
	for {
		for _, target := range c.targets {
			c.sweep(ctx, target)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(c.cfg.Interval):
		}
	}
}

func (c *Collector) sweep(ctx context.Context, target Target) {
	var (
		log       = slog.With("network", target.Network.String())
		published int
		failed    int
		lastErr   error
	)

	publish := func(mac net.HardwareAddr, addr netip.Addr) {
		log.Debug("host found", "address", addr, "mac", mac.String())

		if err := c.publisher.Publish(ctx, mac, addr, c.ttl); err != nil {
			failed++
			lastErr = err

			return
		}

		published++
	}

	// No host answers a request for its own address.
	publish(target.Network.Interface.HardwareAddr, target.Network.Prefix.Addr())

	for addr := range target.Network.Hosts() {
		if ctx.Err() != nil {
			return
		}

		mac, err := target.Resolver.Resolve(addr, c.cfg.Timeout)

		switch {
		case err == nil:
			publish(mac, addr)
		case errors.Is(err, arp.ErrNoReply):
			log.Debug("no reply", "address", addr)
		default:
			failed++
			lastErr = err
		}
	}

	if ctx.Err() != nil {
		return
	}

	if lastErr != nil {
		log.Warn("sweep had errors", "failed", failed, "last_error", lastErr)
	}

	log.Info("sweep finished", "published", published)
}
