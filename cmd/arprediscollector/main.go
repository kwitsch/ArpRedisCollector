// Command arprediscollector keeps the ARP table of the local networks in Redis.
package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/kwitsch/ArpRedisCollector/internal/arp"
	"github.com/kwitsch/ArpRedisCollector/internal/collector"
	"github.com/kwitsch/ArpRedisCollector/internal/config"
	"github.com/kwitsch/ArpRedisCollector/internal/network"
	"github.com/kwitsch/ArpRedisCollector/internal/store"
)

// Exit codes.
const (
	exitOK = iota
	exitConfig
	exitRedis
	exitCollector
)

// client is an ARP client; the tests replace the one with the raw socket.
type client interface {
	collector.Resolver
	io.Closer
}

// system is what the collector needs from the machine.
type system struct {
	networks func(config.ARP) ([]network.Network, error)
	dial     func(*net.Interface) (client, error)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := run(ctx, os.Environ(), config.SecretsDir, system{
		networks: func(cfg config.ARP) ([]network.Network, error) { return network.Local(cfg.Subnets) },
		dial:     func(ifi *net.Interface) (client, error) { return arp.Dial(ifi) },
	})

	stop()

	if err != nil {
		slog.Error("collector failed", "error", err)
	}

	os.Exit(code)
}

// run collects until ctx is done. It returns the exit code.
func run(ctx context.Context, environ []string, secretsDir string, sys system) (int, error) {
	cfg, err := config.Load(environ, secretsDir)
	if err != nil {
		return exitConfig, err
	}

	if cfg.Verbose {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	redis, err := store.Connect(ctx, cfg.Redis)
	if err != nil {
		if ctx.Err() != nil {
			return exitOK, nil
		}

		return exitRedis, err
	}
	defer redis.Close()

	networks, err := sys.networks(cfg.ARP)
	if err != nil {
		return exitCollector, err
	}

	targets := make([]collector.Target, 0, len(networks))

	for _, n := range networks {
		c, err := sys.dial(&n.Interface)
		if err != nil {
			return exitCollector, err
		}
		defer c.Close()

		targets = append(targets, collector.Target{Network: n, Resolver: c})

		slog.Info("collecting", "network", n.String(), "addresses", n.Size())
	}

	collector.New(cfg.ARP, targets, redis).Run(ctx)
	slog.Info("collector stopped")

	return exitOK, nil
}
