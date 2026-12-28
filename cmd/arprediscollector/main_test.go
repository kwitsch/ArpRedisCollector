package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/kwitsch/ArpRedisCollector/internal/arp"
	"github.com/kwitsch/ArpRedisCollector/internal/config"
	"github.com/kwitsch/ArpRedisCollector/internal/network"
)

type fakeClient struct{ closed bool }

func (c *fakeClient) Resolve(addr netip.Addr, _ time.Duration) (net.HardwareAddr, error) {
	if addr == netip.MustParseAddr("192.168.0.10") {
		return net.HardwareAddr{0x1a, 0x2b, 0x3c, 0x4d, 0x2a, 0x4b}, nil
	}

	return nil, arp.ErrNoReply
}

func (c *fakeClient) Close() error {
	c.closed = true

	return nil
}

func fakeSystem(c *fakeClient) system {
	return system{
		networks: func(config.ARP) ([]network.Network, error) {
			return []network.Network{{
				Interface: net.Interface{Name: "eth0", HardwareAddr: net.HardwareAddr{2, 0, 0, 0, 0, 1}},
				Prefix:    netip.MustParsePrefix("192.168.0.1/24"),
			}}, nil
		},
		dial: func(*net.Interface) (client, error) { return c, nil },
	}
}

func TestRun(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	secrets := filepath.Join(t.TempDir(), "missing")
	c := &fakeClient{}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	code := make(chan int, 1)

	go func() {
		got, err := run(ctx, []string{"ARC_REDIS_ADDRESS=" + srv.Addr(), "ARC_ARP_SUBNET_1=192.168.0.0/24"}, secrets, fakeSystem(c))
		if err != nil {
			t.Error(err)
		}

		code <- got
	}()

	for deadline := time.Now().Add(10 * time.Second); len(srv.Keys()) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no entries in redis")
		}
	}

	for mac, want := range map[string]string{"02:00:00:00:00:01": "192.168.0.1", "1a:2b:3c:4d:2a:4b": "192.168.0.10"} {
		if addr, err := srv.Get(mac); addr != want || err != nil {
			t.Errorf("%s: got %q %v, want %s", mac, addr, err, want)
		}

		if ttl := srv.TTL(mac); ttl != 50*time.Minute {
			t.Errorf("%s: got TTL %s", mac, ttl)
		}
	}

	stop()

	select {
	case got := <-code:
		if got != exitOK || !c.closed {
			t.Errorf("exit code %d, socket closed: %v", got, c.closed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
}

func TestExitCodes(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	failing := miniredis.RunT(t)
	failing.SetError("LOADING server is starting")

	noNetwork := fakeSystem(nil)
	noNetwork.networks = func(config.ARP) ([]network.Network, error) { return nil, network.ErrNoMatch }

	noSocket := fakeSystem(nil)
	noSocket.dial = func(*net.Interface) (client, error) { return nil, errors.New("operation not permitted") }

	const subnet = "ARC_ARP_SUBNET_1=192.168.0.0/24"

	for name, test := range map[string]struct {
		environ []string
		sys     system
		want    int
	}{
		"configuration": {nil, fakeSystem(nil), exitConfig},
		"redis":         {[]string{subnet, "ARC_REDIS_ADDRESS=" + failing.Addr(), "ARC_REDIS_ATTEMPTS=1"}, fakeSystem(nil), exitRedis},
		"network":       {[]string{subnet, "ARC_REDIS_ADDRESS=" + srv.Addr()}, noNetwork, exitCollector},
		"socket":        {[]string{subnet, "ARC_REDIS_ADDRESS=" + srv.Addr()}, noSocket, exitCollector},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			code, err := run(t.Context(), test.environ, filepath.Join(t.TempDir(), "missing"), test.sys)
			if code != test.want || err == nil {
				t.Errorf("got %d %v, want %d", code, err, test.want)
			}
		})
	}
}
