package tunnel

import (
	"testing"
	"time"

	"github.com/blackjid/dahua-p2p/ptcp"
)

// ackFrom builds a packet carrying the device's view of how much of our data
// it has consumed, which is the only thing outboundStalled cares about.
func ackFrom(peerRecv uint32) *ptcp.Packet {
	return ptcp.NewPacket(&ptcp.Header{Recv: peerRecv}, ptcp.NewEmptyBody())
}

func newStallTunnel() *Tunnel {
	return &Tunnel{session: ptcp.NewSession()}
}

// A tunnel with nothing outstanding cannot be stalled.
func TestOutboundStalledIdleTunnel(t *testing.T) {
	tn := newStallTunnel()
	if tn.outboundStalled() {
		t.Fatal("idle tunnel reported as stalled")
	}
}

// The first observation of undrained data starts the clock rather than
// firing immediately, so a single slow round never tears a tunnel down.
func TestOutboundStalledFirstObservationStartsClock(t *testing.T) {
	tn := newStallTunnel()
	tn.session.Send(ptcp.NewHeartbeatBody()) // 12 bytes outstanding

	if tn.outboundStalled() {
		t.Fatal("stalled on first observation of outstanding data")
	}
	if tn.lastDrainTime.IsZero() {
		t.Fatal("clock was not started")
	}
}

// This is the production failure: the device keeps sending us packets, so
// inbound liveness stays true, while its Recv counter never advances.
func TestOutboundStalledFiresWhenPeerRecvFrozen(t *testing.T) {
	tn := newStallTunnel()
	tn.session.Send(ptcp.NewHeartbeatBody())

	tn.outboundStalled() // start the clock
	tn.lastDrainTime = time.Now().Add(-outboundStallTimeout - time.Second)

	if !tn.outboundStalled() {
		t.Fatal("frozen peerRecv with outstanding data did not report a stall")
	}
}

// A device that consumes anything at all resets the clock.
func TestOutboundStalledResetsOnDrain(t *testing.T) {
	tn := newStallTunnel()
	tn.session.Send(ptcp.NewHeartbeatBody())
	tn.session.Send(ptcp.NewHeartbeatBody()) // 24 bytes outstanding

	tn.outboundStalled()
	tn.lastDrainTime = time.Now().Add(-outboundStallTimeout - time.Second)

	// Device acknowledges 12 of the 24 bytes: still behind, but draining.
	tn.session.Recv(ackFrom(12))

	if tn.outboundStalled() {
		t.Fatal("stall reported although the device consumed data")
	}
	if time.Since(tn.lastDrainTime) > time.Second {
		t.Fatal("clock was not reset on drain")
	}
}

// Fully caught up clears the condition even if the clock had been running.
func TestOutboundStalledClearsWhenFullyAcked(t *testing.T) {
	tn := newStallTunnel()
	tn.session.Send(ptcp.NewHeartbeatBody())

	tn.outboundStalled()
	tn.lastDrainTime = time.Now().Add(-outboundStallTimeout - time.Second)

	tn.session.Recv(ackFrom(12)) // consumed everything we sent

	if tn.outboundStalled() {
		t.Fatal("stall reported with no outstanding data")
	}
}

// Control-only ACK traffic may advance the peer's message ID while its byte
// counter remains unchanged. This must not trigger the 20s payload-stall
// watchdog for a small outstanding control window.
func TestOutboundStalledAllowsControlAckProgress(t *testing.T) {
	tn := newStallTunnel()
	tn.session.Send(ptcp.NewHeartbeatBody())
	tn.outboundStalled()
	tn.lastDrainTime = time.Now().Add(-outboundStallTimeout - time.Second)

	// The peer acknowledges the message ID but reports no additional bytes.
	tn.session.Recv(ptcp.NewPacket(&ptcp.Header{Recv: 0, RMID: 1}, ptcp.NewEmptyBody()))
	if tn.outboundStalled() {
		t.Fatal("control ACK progress was incorrectly treated as a stalled payload tunnel")
	}
}

// The control-ACK exception is deliberately bounded. A large unacknowledged
// payload window still times out even if message IDs continue to advance.
func TestOutboundStalledStillFiresForLargeUnackedPayload(t *testing.T) {
	tn := newStallTunnel()
	for i := 0; i < 20; i++ {
		tn.session.Send(ptcp.NewPayloadBody(1, make([]byte, 1280)))
	}
	tn.outboundStalled()
	tn.lastDrainTime = time.Now().Add(-outboundStallTimeout - time.Second)
	tn.session.Recv(ptcp.NewPacket(&ptcp.Header{Recv: 0, RMID: 20}, ptcp.NewEmptyBody()))
	if !tn.outboundStalled() {
		t.Fatal("large unacknowledged payload window was incorrectly kept alive by message ACKs")
	}
}

// Hardware log 2026-11-28: the device streamed 11-17 MB to us while its Recv
// counter lagged by a few hundred bytes for >20s. That must not close the
// tunnel.
func TestStallNotFatalWhileInboundPayloadFlows(t *testing.T) {
	tn := newStallTunnel()
	tn.lastPayloadNano.Store(time.Now().Add(-2 * time.Second).UnixNano())
	tn.lastAckTime = time.Now().Add(-time.Second)
	if tn.stallIsFatal() {
		t.Fatal("tunnel with fresh inbound payload was treated as dead")
	}
}

// An idle but chatty device (answering heartbeats, no payload) is alive too.
func TestStallNotFatalWhileDeviceStillSendsPackets(t *testing.T) {
	tn := newStallTunnel()
	tn.lastPayloadNano.Store(time.Now().Add(-5 * time.Minute).UnixNano())
	tn.lastAckTime = time.Now().Add(-3 * time.Second)
	if tn.stallIsFatal() {
		t.Fatal("tunnel whose device is still sending packets was treated as dead")
	}
}

// Stalled outbound AND a silent device is the genuine dead-tunnel case.
func TestStallFatalWhenDeviceSilent(t *testing.T) {
	tn := newStallTunnel()
	tn.lastPayloadNano.Store(time.Now().Add(-5 * time.Minute).UnixNano())
	tn.lastAckTime = time.Now().Add(-outboundStallSilence - 5*time.Second)
	if !tn.stallIsFatal() {
		t.Fatal("silent device with stalled outbound data was not treated as dead")
	}
}

// A tunnel that never heard anything is silent by definition.
func TestStallFatalWhenNothingEverReceived(t *testing.T) {
	tn := newStallTunnel()
	if !tn.stallIsFatal() {
		t.Fatal("tunnel that never received a packet was not treated as dead")
	}
}

func inboundPacket(lmid uint32, body *ptcp.Body) *ptcp.Packet {
	return ptcp.NewPacket(&ptcp.Header{LMID: lmid, PID: 0xFFFF - lmid}, body)
}

// Strictly consecutive LMIDs are the healthy case: nothing is counted.
func TestInboundLMIDAccountingHealthy(t *testing.T) {
	tn := newStallTunnel()
	tn.trace = nopLog
	for i := uint32(10); i < 20; i++ {
		tn.noteInboundLMID(inboundPacket(i, ptcp.NewEmptyBody()))
	}
	if tn.lmidGaps.Load() != 0 || tn.lmidStale.Load() != 0 {
		t.Fatalf("gaps=%d stale=%d, want 0/0", tn.lmidGaps.Load(), tn.lmidStale.Load())
	}
}

// A skipped message is a gap; a late/repeated one is stale, and stale payload
// is counted separately because it can corrupt the TCP byte stream.
func TestInboundLMIDAccountingGapAndStale(t *testing.T) {
	tn := newStallTunnel()
	tn.trace = nopLog
	tn.noteInboundLMID(inboundPacket(1, ptcp.NewEmptyBody()))
	tn.noteInboundLMID(inboundPacket(4, ptcp.NewEmptyBody())) // 2 and 3 missing
	if got := tn.lmidGaps.Load(); got != 2 {
		t.Fatalf("gaps = %d, want 2", got)
	}
	tn.noteInboundLMID(inboundPacket(3, ptcp.NewPayloadBody(1, []byte("late"))))     // late payload
	tn.noteInboundLMID(inboundPacket(4, ptcp.NewCommandBody([]byte{0x1c, 0, 0, 0}))) // repeat
	if tn.lmidStale.Load() != 2 || tn.payloadStale.Load() != 1 {
		t.Fatalf("stale=%d payloadStale=%d, want 2/1", tn.lmidStale.Load(), tn.payloadStale.Load())
	}
}

// LMID wraparound must not look like a huge gap or a stale packet.
func TestInboundLMIDAccountingWraparound(t *testing.T) {
	tn := newStallTunnel()
	tn.trace = nopLog
	tn.noteInboundLMID(inboundPacket(0xFFFFFFFF, ptcp.NewEmptyBody()))
	tn.noteInboundLMID(inboundPacket(0, ptcp.NewEmptyBody()))
	if tn.lmidGaps.Load() != 0 || tn.lmidStale.Load() != 0 {
		t.Fatalf("wraparound miscounted: gaps=%d stale=%d", tn.lmidGaps.Load(), tn.lmidStale.Load())
	}
}
