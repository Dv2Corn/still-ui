package tuic

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	clientquic "github.com/quic-go/quic-go"
)

func audit3SendPacket(t *testing.T, c *clientquic.Conn, mode uint8, assoc, pkt uint16, payload string) {
	t.Helper()
	var b bytes.Buffer
	if err := WritePacket(&b, assoc, pkt, 1, 0, &Address{Type: AddrTypeIPv4, IP: net.IPv4(8, 8, 8, 8), Port: 53}, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	if mode == packetTransportDatagram {
		if err := c.SendDatagram(b.Bytes()); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s, err := c.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
}

func audit3ReceivePacket(c *clientquic.Conn, mode uint8, duration time.Duration) (*PacketHeader, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()
	var r io.Reader
	if mode == packetTransportDatagram {
		b, err := c.ReceiveDatagram(ctx)
		if err != nil {
			return nil, nil, err
		}
		r = bytes.NewReader(b)
	} else {
		s, err := c.AcceptUniStream(ctx)
		if err != nil {
			return nil, nil, err
		}
		defer s.CancelRead(0)
		_ = s.SetReadDeadline(time.Now().Add(duration))
		r = s
	}
	if _, _, err := ReadCommand(r); err != nil {
		return nil, nil, err
	}
	h, err := ReadPacketHeader(r)
	if err != nil {
		return nil, nil, err
	}
	p, err := readPacketPayload(r, h)
	return h, p, err
}

func TestAudit3UDPAssociationMustRecoverAfterBridgeReadFailure(t *testing.T) {
	for _, mode := range []uint8{packetTransportDatagram, packetTransportStream} {
		name := "datagram"
		if mode == packetTransportStream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			relay := startFakeRelay(t, "audit3-recovery@x")
			s, c, id, _ := startLifecycleTestServer(t, relay.addr(), "audit3-recovery@x")
			_, user := authenticatedServerConnection(t, s, id)
			audit3SendPacket(t, c, mode, 42131, 1, "before")
			if _, p, err := audit3ReceivePacket(c, mode, time.Second); err != nil || string(p) != "before" {
				t.Fatalf("initial echo %q %v", p, err)
			}

			relay.dropUDPSessions()
			// The reader hands its relay back on the way out; the shared log cannot say whose reader ended.
			deadline := time.Now().Add(2 * time.Second)
			for user.udpRelays.Load() != 0 {
				if time.Now().After(deadline) {
					t.Fatal("closed relay session did not terminate the response reader")
				}
				time.Sleep(time.Millisecond)
			}
			audit3SendPacket(t, c, mode, 42131, 3, "after")
			_, payload, oldErr := audit3ReceivePacket(c, mode, 300*time.Millisecond)
			// A different association proves QUIC, the relay, and both transport modes remain functional.
			audit3SendPacket(t, c, mode, 42132, 4, "fresh")
			h, p, newErr := audit3ReceivePacket(c, mode, time.Second)
			if newErr != nil || h.AssocID != 42132 || string(p) != "fresh" {
				t.Fatalf("fresh association probe %v %q %v", h, p, newErr)
			}
			if oldErr != nil || string(payload) != "after" {
				t.Fatalf("retained association became receive blackhole after read failure: response %q err=%v; fresh association works; user up=%d down=%d", payload, oldErr, user.Traffic.BytesUp.Load(), user.Traffic.BytesDown.Load())
			}
		})
	}
}

// A client cancels a response stream's read once it holds the packet, and that STOP_SENDING can beat the
// server's FIN; reporting it as a relay failure tore the whole UDP association down (stream-mode CI flake).
func TestResponseStreamThePeerStoppedReadingIsNotARelayFailure(t *testing.T) {
	s, c, id, _ := startLifecycleTestServer(t, "127.0.0.1:1", "response-stop@x")
	conn, _ := authenticatedServerConnection(t, s, id)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := conn.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write([]byte("response")); err != nil {
		t.Fatal(err)
	}
	received, err := c.AcceptUniStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	received.CancelRead(0)
	select {
	case <-stream.Context().Done():
	case <-ctx.Done():
		t.Fatal("the client's STOP_SENDING never reached the server")
	}
	if err := stream.Close(); err != nil && !peerStoppedStream(stream) {
		t.Fatalf("closing a response the peer stopped reading = %v, want nil", err)
	}
}

func TestAudit3FirstTransportReturnsPositiveEchoAfterOppositeModePacket(t *testing.T) {
	for _, first := range []uint8{packetTransportDatagram, packetTransportStream} {
		name := "datagram-first"
		if first == packetTransportStream {
			name = "stream-first"
		}
		t.Run(name, func(t *testing.T) {
			relayAddr := startFakeRelay(t, "audit3-first-mode@x").addr()
			_, c, _, _ := startLifecycleTestServer(t, relayAddr, "audit3-first-mode@x")
			audit3SendPacket(t, c, first, 43221, 1, "first")
			if _, p, err := audit3ReceivePacket(c, first, time.Second); err != nil || string(p) != "first" {
				t.Fatalf("initial mode echo %q %v", p, err)
			}
			audit3SendPacket(t, c, 1-first, 43221, 2, "opposite")
			if _, p, err := audit3ReceivePacket(c, first, time.Second); err != nil || string(p) != "opposite" {
				t.Fatalf("opposite request response did not keep first transport: %q %v", p, err)
			}
		})
	}
}

func TestPeerStoppingOneResponseStreamKeepsItsUDPAssociation(t *testing.T) {
	relayAddr := startFakeRelay(t, "stopped-stream@x").addr()
	// A stream window far below the response holds the server in Write until the stop arrives.
	_, c, _, _ := startLifecycleTestServerWithClient(t, &Relay{Addr: relayAddr},
		"stopped-stream@x", &clientquic.Config{EnableDatagrams: true, InitialStreamReceiveWindow: 16, MaxStreamReceiveWindow: 16})
	audit3SendPacket(t, c, packetTransportStream, 43301, 1, strings.Repeat("x", 1500))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := c.AcceptUniStream(ctx)
	if err != nil {
		t.Fatalf("no response stream for the first packet: %v", err)
	}
	response.CancelRead(0)

	audit3SendPacket(t, c, packetTransportDatagram, 43301, 2, "next")
	if _, p, err := audit3ReceivePacket(c, packetTransportStream, 2*time.Second); err != nil || string(p) != "next" {
		t.Fatalf("stopping one response stream ended its whole association: %q %v", p, err)
	}
}

func TestUDPReaderCleanupCannotDeleteReplacementAssociation(t *testing.T) {
	registry := newUdpAssociationRegistry(1500)
	header := &PacketHeader{AssocID: 7, FragTotal: 1, Size: 1, Addr: &Address{Type: AddrTypeIPv4, IP: net.IPv4(1, 1, 1, 1), Port: 53}}
	old, _, _, complete := registry.feed(packetTransportDatagram, header, []byte("a"))
	if !complete {
		t.Fatal("first packet incomplete")
	}
	registry.dissociate(7)
	replacement, _, _, complete := registry.feed(packetTransportStream, header, []byte("b"))
	if !complete || replacement == old {
		t.Fatal("association generation was reused")
	}
	registry.release(7, old)
	if !registry.touch(7, replacement, time.Now()) {
		t.Fatal("late reader cleanup deleted the new association")
	}
	registry.release(7, replacement)
	if registry.touch(7, replacement, time.Now()) {
		t.Fatal("current reader cleanup retained dead association")
	}
}
