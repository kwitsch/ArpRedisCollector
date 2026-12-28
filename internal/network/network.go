// Package network finds the local networks whose hosts are collected.
package network

import (
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"slices"
)

// ethernetAddrLen is the length of the hardware addresses that ARP can resolve here.
const ethernetAddrLen = 6

// ErrNoMatch means that no local network is in the configured subnets.
var ErrNoMatch = errors.New("no local network matches the configured subnets")

// Network is a local network and the interface that is connected to it.
type Network struct {
	Interface net.Interface
	// Prefix is the own address with the length of the network prefix.
	Prefix netip.Prefix
}

// Local returns the networks of this machine whose own address is in one of the subnets.
func Local(subnets []netip.Prefix) ([]Network, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	var networks []Network

	for _, ifi := range interfaces {
		addrs, err := ifi.Addrs()
		if err != nil {
			slog.Warn("ignoring network interface", "interface", ifi.Name, "error", err)

			continue
		}

		if n, ok := match(ifi, addrs, subnets); ok {
			networks = append(networks, n)
		}
	}

	if len(networks) == 0 {
		return nil, ErrNoMatch
	}

	return networks, nil
}

// match uses the first IPv4 address of the interface, because ARP requests are sent from that one.
func match(ifi net.Interface, addrs []net.Addr, subnets []netip.Prefix) (Network, bool) {
	// A tunnel, for example, has no hardware addresses.
	if len(ifi.HardwareAddr) != ethernetAddrLen {
		return Network{}, false
	}

	for _, a := range addrs {
		prefix, err := netip.ParsePrefix(a.String())
		if err != nil || !prefix.Addr().Is4() || prefix.Addr().IsLoopback() {
			continue
		}

		contains := func(subnet netip.Prefix) bool { return subnet.Contains(prefix.Addr()) }

		return Network{Interface: ifi, Prefix: prefix}, slices.ContainsFunc(subnets, contains)
	}

	return Network{}, false
}

// Hosts returns all host addresses of the network except the own one.
func (n Network) Hosts() iter.Seq[netip.Addr] {
	return func(yield func(netip.Addr) bool) {
		// A /31 or /32 network has no addresses between its first and its last one.
		if n.Size() == 0 {
			return
		}

		first, broadcast := n.bounds()

		for i := first + 1; i < broadcast; i++ {
			addr := netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, i)))
			if addr != n.Prefix.Addr() && !yield(addr) {
				return
			}
		}
	}
}

// Size returns the number of addresses in Hosts.
func (n Network) Size() int64 {
	first, broadcast := n.bounds()
	size := max(int64(broadcast-first)-1, 0)

	if size > 0 && n.Prefix.Addr() != n.Prefix.Masked().Addr() {
		size--
	}

	return size
}

// String returns the interface and the network, for example eth0 192.168.0.0/24.
func (n Network) String() string {
	return n.Interface.Name + " " + n.Prefix.Masked().String()
}

// bounds returns the network address and the broadcast address.
func (n Network) bounds() (first, broadcast uint32) {
	bytes := n.Prefix.Masked().Addr().As4()
	first = binary.BigEndian.Uint32(bytes[:])

	return first, first | math.MaxUint32>>n.Prefix.Bits()
}
