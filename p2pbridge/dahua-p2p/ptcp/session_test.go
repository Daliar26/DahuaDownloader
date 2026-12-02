package ptcp

import "testing"

func recvLMID(s *Session, lmid uint32, body *Body) {
	s.Recv(NewPacket(&Header{LMID: lmid}, body))
}

// A retransmitted older packet must not rewind the RMID we echo to the device.
func TestRecvDoesNotRewindRMIDOnRetransmit(t *testing.T) {
	s := NewSession()
	recvLMID(s, 10, NewEmptyBody())
	recvLMID(s, 11, NewHeartbeatBody())
	recvLMID(s, 7, NewCommandBody([]byte{0x1c, 0, 0, 0})) // late/retransmitted

	p := s.Send(NewEmptyBody())
	if p.Header.RMID != 11 {
		t.Fatalf("RMID = %d after an old packet, want 11", p.Header.RMID)
	}
}

// RMID follows the device forward, including across uint32 wraparound.
func TestRecvAdvancesRMIDAcrossWrap(t *testing.T) {
	s := NewSession()
	recvLMID(s, 0xFFFFFFFE, NewEmptyBody())
	recvLMID(s, 0xFFFFFFFF, NewEmptyBody())
	recvLMID(s, 0, NewEmptyBody())
	if got := s.Send(NewEmptyBody()).Header.RMID; got != 0 {
		t.Fatalf("RMID = %d after wrap, want 0", got)
	}
}

// A large jump (device restarted its numbering, or an unexpected initial
// value) is accepted rather than freezing the field.
func TestRecvAcceptsLargeJumps(t *testing.T) {
	s := NewSession()
	recvLMID(s, 5, NewEmptyBody())
	recvLMID(s, 0x90000000, NewEmptyBody())
	if got := s.Send(NewEmptyBody()).Header.RMID; got != 0x90000000 {
		t.Fatalf("RMID = %#x, want 0x90000000", got)
	}
}

// Byte accounting is unchanged: every received body counts.
func TestRecvCountsBodyBytes(t *testing.T) {
	s := NewSession()
	recvLMID(s, 1, NewHeartbeatBody()) // 12 bytes
	if got := s.Stats().Recv; got != 12 {
		t.Fatalf("Recv = %d, want 12", got)
	}
}
