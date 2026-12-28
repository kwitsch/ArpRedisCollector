package collector

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kwitsch/ArpRedisCollector/internal/arp"
	"github.com/kwitsch/ArpRedisCollector/internal/config"
	"github.com/kwitsch/ArpRedisCollector/internal/network"
)

var ownMAC = net.HardwareAddr{2, 0, 0, 0, 0, 1}

// fakeResolver knows some hosts. All others cost the whole timeout, as in a real network.
type fakeResolver struct {
	hosts map[string]net.HardwareAddr
	errs  map[string]error
	calls int
}

func (r *fakeResolver) Resolve(addr netip.Addr, timeout time.Duration) (net.HardwareAddr, error) {
	r.calls++

	if err := r.errs[addr.String()]; err != nil {
		return nil, err
	}

	if mac, ok := r.hosts[addr.String()]; ok {
		return mac, nil
	}

	time.Sleep(timeout)

	return nil, arp.ErrNoReply
}

type entry struct {
	addr string
	ttl  time.Duration
}

type fakePublisher struct {
	entries map[string]entry
	count   int
	err     error
}

func (p *fakePublisher) Publish(_ context.Context, mac net.HardwareAddr, addr netip.Addr, ttl time.Duration) error {
	p.count++

	if p.err != nil {
		return p.err
	}

	if p.entries == nil {
		p.entries = map[string]entry{}
	}

	p.entries[mac.String()] = entry{addr.String(), ttl}

	return nil
}

func target(prefix string, r Resolver) Target {
	return Target{
		Network: network.Network{
			Interface: net.Interface{Name: "eth0", HardwareAddr: ownMAC},
			Prefix:    netip.MustParsePrefix(prefix),
		},
		Resolver: r,
	}
}

var cfg = config.ARP{Interval: 5 * time.Minute, Timeout: 200 * time.Millisecond}

func TestRunPublishesHostsAndOwnAddress(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		resolver := &fakeResolver{
			hosts: map[string]net.HardwareAddr{"192.168.0.3": {2, 0, 0, 0, 0, 3}, "192.168.0.6": {2, 0, 0, 0, 0, 6}},
			// One failing host does not end the sweep.
			errs: map[string]error{"192.168.0.4": errors.New("no buffer space available")},
		}
		publisher := &fakePublisher{}
		ctx, stop := context.WithCancel(t.Context())
		start := time.Now()
		ended := make(chan struct{})

		go func() {
			defer close(ended)

			New(cfg, []Target{target("192.168.0.2/29", resolver)}, publisher).Run(ctx)
		}()

		time.Sleep(time.Minute)
		synctest.Wait()

		want := map[string]entry{
			"02:00:00:00:00:01": {"192.168.0.2", 50 * time.Minute},
			"02:00:00:00:00:03": {"192.168.0.3", 50 * time.Minute},
			"02:00:00:00:00:06": {"192.168.0.6", 50 * time.Minute},
		}
		if !maps.Equal(publisher.entries, want) {
			t.Errorf("got %v, want %v", publisher.entries, want)
		}

		if resolver.calls != 5 {
			t.Errorf("got %d requests in the first sweep, want 5", resolver.calls)
		}

		// The first sweep took two timeouts; the pause follows after it.
		time.Sleep(time.Until(start.Add(cfg.Interval + 2*cfg.Timeout - time.Millisecond)))
		synctest.Wait()

		if resolver.calls != 5 {
			t.Error("second sweep started before the end of the pause")
		}

		time.Sleep(time.Minute)
		synctest.Wait()

		if resolver.calls != 10 {
			t.Errorf("got %d requests after two sweeps, want 10", resolver.calls)
		}

		stop()
		<-ended
	})
}

// More hosts than any queue can hold: earlier versions blocked forever in the second sweep.
func TestRunLargeNetwork(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		resolver := &fakeResolver{}
		ctx, stop := context.WithTimeout(t.Context(), 8*time.Hour)

		defer stop()

		New(cfg, []Target{target("10.0.0.1/16", resolver)}, &fakePublisher{}).Run(ctx)

		if resolver.calls < 2*65533 {
			t.Errorf("got %d requests, want two complete sweeps", resolver.calls)
		}
	})
}

func TestRunStopsDuringSweep(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()

		start := time.Now()

		New(cfg, []Target{target("10.0.0.1/16", &fakeResolver{})}, &fakePublisher{}).Run(ctx)

		if took := time.Since(start); took > time.Second+cfg.Timeout {
			t.Errorf("stopped after %s", took)
		}
	})
}

func TestRunContinuesWhenPublishingFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		publisher := &fakePublisher{err: errors.New("connection refused")}
		resolver := &fakeResolver{hosts: map[string]net.HardwareAddr{"192.168.0.1": {2, 0, 0, 0, 0, 3}}}
		ctx, stop := context.WithTimeout(t.Context(), cfg.Interval+time.Second)

		defer stop()

		New(cfg, []Target{target("192.168.0.2/30", resolver)}, publisher).Run(ctx)

		if publisher.count != 4 {
			t.Errorf("got %d attempts in two sweeps, want 4", publisher.count)
		}
	})
}

func TestTTL(t *testing.T) {
	t.Parallel()

	static := cfg
	static.StaticTable = true

	for name, test := range map[string]struct {
		cfg      config.ARP
		prefixes []string
		want     time.Duration
	}{
		"ten intervals": {cfg, []string{"192.168.0.1/24"}, 50 * time.Minute},
		"static table":  {static, []string{"192.168.0.1/24"}, 0},
		// A sweep takes 3h38m: ten intervals would drop the entries before the next one.
		"large network": {cfg, []string{"10.0.0.1/16"}, 2 * (5*time.Minute + 65533*200*time.Millisecond)},
		"two networks":  {cfg, []string{"10.0.0.1/18", "10.1.0.1/18"}, 2 * (5*time.Minute + 2*16381*200*time.Millisecond)},
	} {
		var targets []Target
		for _, prefix := range test.prefixes {
			targets = append(targets, target(prefix, nil))
		}

		if got := ttl(test.cfg, targets); got != test.want {
			t.Errorf("%s: got %s, want %s", name, got, test.want)
		}
	}
}
