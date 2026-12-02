package dh

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/blackjid/dahua-p2p/ptcp"
)

// pair returns a client whose remote is a fake agent socket, plus that socket.
func pair(t *testing.T) (*UDPClient, *UDPClient) {
	t.Helper()
	client, err := NewUDPClient(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := NewUDPClient(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); agent.Close() })
	if err := client.Connect("127.0.0.1", agent.LocalPort()); err != nil {
		t.Fatal(err)
	}
	if err := agent.Connect("127.0.0.1", client.LocalPort()); err != nil {
		t.Fatal(err)
	}
	return client, agent
}

func syncBytes() []byte {
	return ptcp.NewSession().Send(ptcp.NewSyncBody()).Serialize()
}

// Regression for "invalid PTCP magic": the agent sends a second non-PTCP
// datagram (NAT info) before the SYNC response.
func TestAwaitPTCPSyncSkipsLeadingGarbage(t *testing.T) {
	client, agent := pair(t)
	go func() {
		_, _ = agent.ReadRaw(time.Second) // our SYNC
		_ = agent.Send([]byte("<body><Nat>duplicate NAT info</Nat></body>"))
		_ = agent.Send([]byte{0x00, 0x01, 0x02})
		_ = agent.Send(ptcp.NewSession().Send(ptcp.NewEmptyBody()).Serialize())
		_ = agent.Send(syncBytes())
	}()

	var traced int
	pkt, err := awaitPTCPSync(client, syncBytes(), 5*time.Second, func(string, ...any) { traced++ })
	if err != nil {
		t.Fatalf("awaitPTCPSync: %v", err)
	}
	if pkt.Body.Type != ptcp.BodyTypeSync {
		t.Fatalf("body type = %d, want SYNC", int(pkt.Body.Type))
	}
	if traced < 3 {
		t.Fatalf("expected skipped datagrams to be traced, got %d trace lines", traced)
	}
}

// A lost first SYNC is retransmitted instead of costing the full timeout.
func TestAwaitPTCPSyncResendsLostSync(t *testing.T) {
	client, agent := pair(t)
	got := make(chan int, 1)
	go func() {
		// Ignore the first SYNC, answer the retransmission.
		_, _ = agent.ReadRaw(time.Second)
		if _, err := agent.ReadRaw(syncResendInterval + time.Second); err != nil {
			got <- 0
			return
		}
		got <- 1
		_ = agent.Send(syncBytes())
	}()

	start := time.Now()
	if _, err := awaitPTCPSync(client, syncBytes(), 8*time.Second, nil); err != nil {
		t.Fatalf("awaitPTCPSync: %v", err)
	}
	if <-got != 1 {
		t.Fatal("SYNC was never retransmitted")
	}
	if time.Since(start) > 6*time.Second {
		t.Fatalf("took %s; should complete shortly after the first resend", time.Since(start))
	}
}

// With only garbage the wait ends in a timeout-flavoured error, so the
// existing UDP-timeout retry logic still applies.
func TestAwaitPTCPSyncTimesOut(t *testing.T) {
	client, agent := pair(t)
	go func() {
		for i := 0; i < 3; i++ {
			_ = agent.Send([]byte("not ptcp"))
			time.Sleep(100 * time.Millisecond)
		}
	}()
	_, err := awaitPTCPSync(client, syncBytes(), 700*time.Millisecond, nil)
	if err == nil {
		t.Fatal("expected a timeout")
	}
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("error %v is not a timeout net.Error", err)
	}
}
