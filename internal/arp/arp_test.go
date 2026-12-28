package arp

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mdlayher/arp"
	"github.com/mdlayher/ethernet"
	"github.com/mdlayher/packet"
)

var (
	ownMAC  = net.HardwareAddr{2, 0, 0, 0, 0, 1}
	hostMAC = net.HardwareAddr{0x1a, 0x2b, 0x3c, 0x4d, 0x2a, 0x4b}
	host    = netip.MustParseAddr("192.168.0.10")
	other   = netip.MustParseAddr("192.168.0.11")
)

// fakeConn stands in for the raw socket, so that no test sends ARP traffic. It
// answers a request for an address in hosts and first delivers the frames in noise.
type fakeConn struct {
	net.PacketConn

	hosts    map[netip.Addr]net.HardwareAddr
	noise    [][]byte
	writeErr error

	deadline time.Time
	queue    [][]byte
}

func (c *fakeConn) SetDeadline(t time.Time) error {
	c.deadline = t

	return nil
}

func (c *fakeConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}

	var frame ethernet.Frame
	if err := frame.UnmarshalBinary(b); err != nil {
		return 0, err
	}

	var request arp.Packet
	if err := request.UnmarshalBinary(frame.Payload); err != nil {
		return 0, err
	}

	c.queue = append(c.queue, c.noise...)

	if mac, ok := c.hosts[request.TargetIP]; ok && request.Operation == arp.OperationRequest {
		c.queue = append(c.queue, reply(mac, request.TargetIP))
	}

	return len(b), nil
}

func (c *fakeConn) ReadFrom(b []byte) (int, net.Addr, error) {
	if len(c.queue) == 0 {
		time.Sleep(time.Until(c.deadline))

		return 0, nil, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}
	}

	n := copy(b, c.queue[0])
	c.queue = c.queue[1:]

	return n, &packet.Addr{}, nil
}

func reply(mac net.HardwareAddr, addr netip.Addr) []byte {
	p, err := arp.NewPacket(arp.OperationReply, mac, addr, ownMAC, netip.MustParseAddr("192.168.0.1"))
	if err != nil {
		panic(err)
	}

	payload, err := p.MarshalBinary()
	if err != nil {
		panic(err)
	}

	frame := &ethernet.Frame{Destination: ownMAC, Source: mac, EtherType: ethernet.EtherTypeARP, Payload: payload}

	b, err := frame.MarshalBinary()
	if err != nil {
		panic(err)
	}

	return b
}

func newClient(t *testing.T, conn *fakeConn) *Client {
	t.Helper()

	// The library reads the sender address from a real interface; the loopback always has one.
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skipf("no loopback interface: %v", err)
	}

	lo.HardwareAddr = ownMAC

	client, err := arp.New(lo, conn)
	if err != nil {
		t.Fatal(err)
	}

	return &Client{client: client}
}

func TestResolve(t *testing.T) {
	t.Parallel()

	client := newClient(t, &fakeConn{
		hosts: map[netip.Addr]net.HardwareAddr{host: hostMAC},
		// A late reply of another host must not be taken for the answer.
		noise: [][]byte{reply(ownMAC, other)},
	})

	mac, err := client.Resolve(host, time.Second)
	if err != nil || mac.String() != hostMAC.String() {
		t.Errorf("got %v %v, want %v", mac, err, hostMAC)
	}
}

func TestResolveTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newClient(t, &fakeConn{noise: [][]byte{reply(ownMAC, other)}})
		start := time.Now()

		if mac, err := client.Resolve(host, 200*time.Millisecond); !errors.Is(err, ErrNoReply) {
			t.Errorf("got %v %v", mac, err)
		}

		if took := time.Since(start); took != 200*time.Millisecond {
			t.Errorf("took %s", took)
		}
	})
}

func TestResolveFailure(t *testing.T) {
	t.Parallel()

	failure := errors.New("network is down")
	client := newClient(t, &fakeConn{writeErr: failure})

	if _, err := client.Resolve(host, time.Second); !errors.Is(err, failure) || errors.Is(err, ErrNoReply) {
		t.Errorf("got error %v", err)
	}
}
