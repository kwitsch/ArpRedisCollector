package store

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/kwitsch/ArpRedisCollector/internal/config"
)

func connect(t *testing.T, srv *miniredis.Miniredis) *Store {
	t.Helper()

	s, err := Connect(t.Context(), config.Redis{Address: srv.Addr(), Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

// The key and the value are the format that TinyMacDns reads. They are written out here on
// purpose: a change of this test means that the two services no longer fit together.
func TestFormatForTinyMacDns(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	s := connect(t, srv)
	mac := net.HardwareAddr{0x1a, 0x2b, 0x3c, 0x4d, 0x2a, 0x4b}

	for _, ttl := range []time.Duration{50 * time.Minute, 0} {
		if err := s.Publish(t.Context(), mac, netip.MustParseAddr("192.168.0.10"), ttl); err != nil {
			t.Fatal(err)
		}

		if value, err := srv.Get("1a:2b:3c:4d:2a:4b"); value != "192.168.0.10" || err != nil {
			t.Errorf("got %q %v", value, err)
		}

		if got := srv.TTL("1a:2b:3c:4d:2a:4b"); got != ttl {
			t.Errorf("got TTL %s, want %s", got, ttl)
		}
	}

	if keys := srv.Keys(); len(keys) != 1 {
		t.Errorf("got keys %v", keys)
	}
}

func TestPublishReportsFailure(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	s := connect(t, srv)
	srv.SetError("OOM command not allowed")

	if err := s.Publish(t.Context(), net.HardwareAddr{1}, netip.MustParseAddr("192.168.0.10"), 0); err == nil {
		t.Error("got no error")
	}
}

func TestConnectUsesCredentialsAndDatabase(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	srv.RequireUserAuth("user", "secret")

	cfg := config.Redis{Address: srv.Addr(), Username: "user", Password: "secret", Database: 3, Attempts: 1}

	s, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.Publish(t.Context(), net.HardwareAddr{0, 0, 0, 0, 0, 1}, netip.MustParseAddr("192.168.0.1"), 0); err != nil {
		t.Fatal(err)
	}

	if value, err := srv.DB(3).Get("00:00:00:00:00:01"); value != "192.168.0.1" || err != nil {
		t.Errorf("got %q %v", value, err)
	}

	cfg.Password = "wrong"
	if _, err := Connect(t.Context(), cfg); err == nil {
		t.Error("connected with a wrong password")
	}
}

// The attempts and the cooldown give Redis the time to start.
func TestConnectWaitsForServer(t *testing.T) {
	t.Parallel()

	srv := miniredis.RunT(t)
	// Not LOADING: the Redis client repeats a command after that by itself.
	srv.SetError("ERR not ready")

	const cooldown = 300 * time.Millisecond

	cfg := config.Redis{Address: srv.Addr(), Attempts: 2, Cooldown: cooldown}
	start := time.Now()

	if _, err := Connect(t.Context(), cfg); err == nil {
		t.Error("connected to a server that is not ready")
	}

	if took := time.Since(start); took < cooldown {
		t.Errorf("gave up after %s, before the cooldown of %s", took, cooldown)
	}

	cfg.Attempts = 100

	time.AfterFunc(cooldown, func() { srv.SetError("") })

	s, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	_ = s.Close()
}
