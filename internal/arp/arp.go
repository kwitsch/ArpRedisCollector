// Package arp asks the hosts of a local network for their hardware addresses.
package arp

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/mdlayher/arp"
)

// ErrNoReply means that no host answered for the address in time.
var ErrNoReply = errors.New("no reply")

// Client sends ARP requests over one network interface. It is not safe for concurrent use.
type Client struct {
	client *arp.Client
}

// Dial opens a raw socket on the interface. This needs CAP_NET_RAW.
func Dial(ifi *net.Interface) (*Client, error) {
	client, err := arp.Dial(ifi)
	if err != nil {
		return nil, fmt.Errorf("open ARP socket on %s: %w", ifi.Name, err)
	}

	return &Client{client: client}, nil
}

// Resolve returns the hardware address of the host with the IPv4 address, or ErrNoReply after the timeout.
func (c *Client) Resolve(addr netip.Addr, timeout time.Duration) (net.HardwareAddr, error) {
	if err := c.client.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, fmt.Errorf("set timeout: %w", err)
	}

	mac, err := c.client.Resolve(addr)
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return nil, ErrNoReply
	}

	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", addr, err)
	}

	return mac, nil
}

// Close closes the socket.
func (c *Client) Close() error {
	return c.client.Close()
}
