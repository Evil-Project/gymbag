package tcpguard

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"gymbag/internal/config"
	"gymbag/internal/store"
)

// recordingUpstream returns a dialer whose upstream side records every byte it receives (until the client side
// closes or a short idle timeout passes) and optionally answers with reply.
func recordingUpstream(reply []byte) (func(context.Context, string, string) (net.Conn, error), <-chan []byte) {
	got := make(chan []byte, 4)
	dial := func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			var buf bytes.Buffer
			tmp := make([]byte, 4096)
			for {
				_ = c2.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				n, err := c2.Read(tmp)
				buf.Write(tmp[:n])
				if err != nil {
					break
				}
			}
			if len(reply) > 0 {
				_ = c2.SetWriteDeadline(time.Now().Add(time.Second))
				_, _ = c2.Write(reply)
			}
			got <- buf.Bytes()
		}()
		return c1, nil
	}
	return dial, got
}

// paddedLoginHandshake builds a Handshake (nextState=2) whose frame body is exactly bodyLen bytes long, framed with
// lengthPrefix instead of a minimal VarInt. Vanilla's legacy-ping handler falls through to the modern frame decoder
// for "FE 00 ..." and "FE 01 <not FA> ...", which reads 0xFE 0x00 as a (non-minimal) VarInt of 126.
func paddedLoginHandshake(t *testing.T, lengthPrefix []byte, bodyLen int) []byte {
	t.Helper()
	build := func(addr string) []byte {
		var p []byte
		p = AppendVarInt(p, 0x00)
		p = AppendVarInt(p, 767)
		p = AppendVarInt(p, int32(len(addr)))
		p = append(p, addr...)
		p = append(p, 0x63, 0xDD)
		p = AppendVarInt(p, 2)
		return p
	}
	for pad := 0; pad < bodyLen; pad++ {
		// The address length VarInt grows to two bytes at 128, so search for the padding that lands exactly.
		if body := build("mc.example.com" + strings.Repeat("a", pad)); len(body) == bodyLen {
			return append(append([]byte(nil), lengthPrefix...), body...)
		}
	}
	t.Fatalf("cannot pad a handshake body to exactly %d bytes", bodyLen)
	return nil
}

func newLegacyPingTestProxy(t *testing.T) *MinecraftProxy {
	t.Helper()
	st := store.NewMemoryStore()
	mcCfg := config.DefaultMinecraftConfig()
	mcCfg.Enabled = true
	mcCfg.Upstream = "127.0.0.1:45565"
	mcCfg.VerifyLevel = config.VerifyLevelAlways
	return NewMinecraftProxy(mcCfg, config.VerifyServerConfig{}, nil, "verify", st, st, nil, "203.0.113.200", nil)
}

func runMinecraftClient(t *testing.T, proxy *MinecraftProxy, clientIP string, send []byte) []byte {
	t.Helper()
	cClient, cServer := net.Pipe()
	wrapped := &addrConn{Conn: cServer, local: mustTCPAddr("203.0.113.200", 25565), remote: mustTCPAddr(clientIP, 55000)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		proxy.HandleConn(context.Background(), wrapped)
	}()
	go func() {
		_ = cClient.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, _ = cClient.Write(send)
	}()
	_ = cClient.SetReadDeadline(time.Now().Add(3 * time.Second))
	out, _ := io.ReadAll(cClient)
	_ = cClient.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("HandleConn did not return")
	}
	return out
}

// TestLegacyPingPrefixCannotSmuggleLogin reproduces a verification bypass: a modern Login handshake whose frame
// length starts with 0xFE was relayed raw to the backend as a "legacy ping", skipping proof-of-work entirely.
func TestLegacyPingPrefixCannotSmuggleLogin(t *testing.T) {
	cases := map[string][]byte{
		"FE 00 (non-minimal varint 126)": paddedLoginHandshake(t, []byte{0xFE, 0x00}, 126),
		"FE 01 (varint 254)":             paddedLoginHandshake(t, []byte{0xFE, 0x01}, 254),
	}
	for name, hs := range cases {
		t.Run(name, func(t *testing.T) {
			proxy := newLegacyPingTestProxy(t)
			dial, got := recordingUpstream(nil)
			proxy.dialer = dial
			payload := append(append([]byte(nil), hs...), buildMCLoginStartPacket("Mallory")...)
			_ = runMinecraftClient(t, proxy, "198.51.100.7", payload)
			select {
			case upstreamBytes := <-got:
				if bytes.Contains(upstreamBytes, []byte("Mallory")) || bytes.Contains(upstreamBytes, []byte("mc.example.com")) {
					t.Fatalf("unverified client smuggled a Login to the backend via a 0xFE prefix: %q", upstreamBytes)
				}
			case <-time.After(1500 * time.Millisecond):
				// Nothing reached the backend at all, which is also fine.
			}
		})
	}
}

func legacy16Ping(host string, port int32) []byte {
	encode := func(s string) []byte {
		units := utf16.Encode([]rune(s))
		out := make([]byte, 2*len(units))
		for i, u := range units {
			binary.BigEndian.PutUint16(out[2*i:], u)
		}
		return out
	}
	channel := encode("MC|PingHost")
	hostBytes := encode(host)
	var data []byte
	data = append(data, 74) // protocol version (1.6.2)
	data = binary.BigEndian.AppendUint16(data, uint16(len(hostBytes)/2))
	data = append(data, hostBytes...)
	data = binary.BigEndian.AppendUint32(data, uint32(port))

	out := []byte{0xFE, 0x01, 0xFA}
	out = binary.BigEndian.AppendUint16(out, uint16(len(channel)/2))
	out = append(out, channel...)
	out = binary.BigEndian.AppendUint16(out, uint16(len(data)))
	out = append(out, data...)
	return out
}

// TestGenuineLegacyPingsStillReachBackend keeps old clients' server-list pings working: each well-formed legacy
// ping is forwarded exactly and the backend's kick-packet answer reaches the client.
func TestGenuineLegacyPingsStillReachBackend(t *testing.T) {
	reply := []byte{0xFF, 0x00, 0x03, 0x00, 'M', 0x00, 'O', 0x00, 'T'}
	cases := map[string][]byte{
		"pre-1.4": {0xFE},
		"1.4-1.5": {0xFE, 0x01},
		"1.6":     legacy16Ping("mc.example.com", 25565),
	}
	for name, ping := range cases {
		t.Run(name, func(t *testing.T) {
			proxy := newLegacyPingTestProxy(t)
			dial, got := recordingUpstream(reply)
			proxy.dialer = dial
			out := runMinecraftClient(t, proxy, "203.0.113.9", ping)
			if !bytes.Equal(out, reply) {
				t.Fatalf("client got %x, want the backend's legacy ping reply %x", out, reply)
			}
			select {
			case upstreamBytes := <-got:
				if !bytes.Equal(upstreamBytes, ping) {
					t.Fatalf("backend got %x, want exactly the legacy ping %x", upstreamBytes, ping)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("legacy ping never reached the backend")
			}
		})
	}
}

// TestLegacyPingWithTrailingDataIsNotForwarded drops pings followed by extra bytes instead of relaying them.
func TestLegacyPingWithTrailingDataIsNotForwarded(t *testing.T) {
	proxy := newLegacyPingTestProxy(t)
	dial, got := recordingUpstream(nil)
	proxy.dialer = dial
	payload := append(legacy16Ping("mc.example.com", 25565), buildMCLoginStartPacket("Mallory")...)
	_ = runMinecraftClient(t, proxy, "198.51.100.8", payload)
	select {
	case upstreamBytes := <-got:
		if bytes.Contains(upstreamBytes, []byte("Mallory")) {
			t.Fatalf("bytes after a legacy ping reached the backend: %q", upstreamBytes)
		}
	case <-time.After(1500 * time.Millisecond):
	}
}

// A panic while handling one connection must be contained to that connection.
func TestRecoverConnPanicContainsPanics(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c2.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c1.Close()
		defer recoverConnPanic(nil, "test", c1)
		panic("malformed packet")
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine did not finish")
	}
}

// Shutdown must end a legacy-ping exchange whose backend never answers, instead of leaving both sockets open until
// the 10-second relay deadline.
func TestLegacyPingRelayStopsWhenContextEnds(t *testing.T) {
	proxy := newLegacyPingTestProxy(t)
	received := make(chan struct{})
	proxy.dialer = func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			buf := make([]byte, 64)
			if _, err := c2.Read(buf); err == nil {
				close(received)
			}
			_, _ = io.Copy(io.Discard, c2) // never answer; returns once the proxy closes its side
		}()
		return c1, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cClient, cServer := net.Pipe()
	defer cClient.Close()
	wrapped := &addrConn{Conn: cServer, local: mustTCPAddr("203.0.113.200", 25565), remote: mustTCPAddr("203.0.113.9", 55000)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		proxy.HandleConn(ctx, wrapped)
	}()
	go func() { _, _ = cClient.Write([]byte{0xFE, 0x01}) }()
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("legacy ping never reached the backend")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("HandleConn kept the legacy-ping exchange open after its context ended")
	}
}
