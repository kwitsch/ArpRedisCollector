package network

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
)

func addr(t *testing.T, cidr string) net.Addr {
	t.Helper()

	ip, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}

	return &net.IPNet{IP: ip, Mask: ipNet.Mask}
}

func TestMatch(t *testing.T) {
	t.Parallel()

	mac := net.HardwareAddr{2, 0, 0, 0, 0, 1}

	for name, test := range map[string]struct {
		mac     net.HardwareAddr
		addrs   []string
		subnets []string
		want    string
	}{
		"in subnet":           {mac, []string{"192.168.0.5/24"}, []string{"192.168.0.0/24"}, "192.168.0.5/24"},
		"second subnet":       {mac, []string{"192.168.0.5/24"}, []string{"10.0.0.0/8", "192.168.0.0/16"}, "192.168.0.5/24"},
		"outside":             {mac, []string{"192.168.1.5/24"}, []string{"192.168.0.0/24"}, ""},
		"IPv6 first":          {mac, []string{"fe80::1/64", "192.168.0.5/24"}, []string{"192.168.0.0/24"}, "192.168.0.5/24"},
		"only IPv6":           {mac, []string{"fe80::1/64"}, []string{"192.168.0.0/24"}, ""},
		"no address":          {mac, nil, []string{"0.0.0.0/0"}, ""},
		"loopback":            {mac, []string{"127.0.0.1/8"}, []string{"0.0.0.0/0"}, ""},
		"no hardware address": {nil, []string{"192.168.0.5/24"}, []string{"192.168.0.0/24"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				addrs   []net.Addr
				subnets []netip.Prefix
			)

			for _, a := range test.addrs {
				addrs = append(addrs, addr(t, a))
			}

			for _, s := range test.subnets {
				subnets = append(subnets, netip.MustParsePrefix(s))
			}

			got, ok := match(net.Interface{Name: "eth0", HardwareAddr: test.mac}, addrs, subnets)
			if ok != (test.want != "") || ok && got.Prefix.String() != test.want {
				t.Errorf("got %v %v, want %q", got.Prefix, ok, test.want)
			}
		})
	}
}

func TestHosts(t *testing.T) {
	t.Parallel()

	for prefix, want := range map[string][]string{
		"192.168.0.2/29":     {"192.168.0.1", "192.168.0.3", "192.168.0.4", "192.168.0.5", "192.168.0.6"},
		"192.168.0.9/30":     {"192.168.0.10"},
		"192.168.0.1/31":     nil,
		"192.168.0.1/32":     nil,
		"255.255.255.255/32": nil,
		"255.255.255.253/30": {"255.255.255.254"},
	} {
		n := Network{Prefix: netip.MustParsePrefix(prefix)}

		var got []string
		for host := range n.Hosts() {
			got = append(got, host.String())
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", prefix, got, want)
		}

		if n.Size() != int64(len(want)) {
			t.Errorf("%s: got size %d, want %d", prefix, n.Size(), len(want))
		}
	}

	if size := (Network{Prefix: netip.MustParsePrefix("10.1.2.3/16")}).Size(); size != 65533 {
		t.Errorf("/16: got size %d", size)
	}
}

// Reads the interfaces of the machine, but sends nothing.
func TestLocalWithoutMatch(t *testing.T) {
	t.Parallel()

	// TEST-NET-1 is never assigned.
	if networks, err := Local([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}); !errors.Is(err, ErrNoMatch) {
		t.Errorf("got %v, %v", networks, err)
	}
}
