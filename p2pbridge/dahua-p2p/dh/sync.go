package dh

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/blackjid/dahua-p2p/ptcp"
)

// syncResendInterval is how often the unanswered SYNC is retransmitted while
// waiting for the peer's SYNC response.
const syncResendInterval = 2 * time.Second

// awaitPTCPSync waits for the peer's PTCP SYNC response on client.
//
// The agent (and the device) can put other datagrams in front of the SYNC
// response: a second copy of the NAT-info packet, or an empty ACK. The old
// code took the very next datagram and failed the whole handshake with
// "invalid PTCP magic" when it was not the SYNC (hardware log 2026-11-30
// 05:20). Datagrams that are not a PTCP SYNC are skipped and traced instead;
// client.Recv already discards anything not sent by the peer's address.
//
// The SYNC itself is retransmitted (same bytes, so no session counters move)
// every syncResendInterval, since a lost UDP datagram otherwise costs the
// full timeout.
func awaitPTCPSync(client *UDPClient, syncPacket []byte, timeout time.Duration, trace func(string, ...any)) (*ptcp.Packet, error) {
	if trace == nil {
		trace = func(string, ...any) {}
	}
	deadline := time.Now().Add(timeout)
	var skipped int
	var lastSkip error
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		wait := syncResendInterval
		if remaining < wait {
			wait = remaining
		}
		data, err := client.ReadRaw(wait)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if time.Until(deadline) > 0 {
					if sendErr := client.Send(syncPacket); sendErr != nil {
						return nil, fmt.Errorf("failed to resend PTCP sync: %w", sendErr)
					}
				}
				continue
			}
			return nil, err
		}
		pkt, perr := ptcp.ParsePacket(data)
		if perr != nil {
			skipped++
			lastSkip = perr
			trace("PTCP sync wait: skipping non-PTCP datagram len=%d err=%v first=%s", len(data), perr, firstHex(data, 24))
			continue
		}
		if pkt.Body.Type != ptcp.BodyTypeSync {
			skipped++
			lastSkip = fmt.Errorf("body type %d is not SYNC", int(pkt.Body.Type))
			trace("PTCP sync wait: skipping PTCP packet with body type=%d len=%d", int(pkt.Body.Type), len(data))
			continue
		}
		if skipped > 0 {
			trace("PTCP sync wait: got SYNC after skipping %d datagram(s)", skipped)
		}
		return pkt, nil
	}
	if lastSkip != nil {
		return nil, fmt.Errorf("no PTCP SYNC response within %s (skipped %d other datagram(s), last: %v): %w",
			timeout, skipped, lastSkip, errSyncTimeout)
	}
	return nil, fmt.Errorf("no PTCP SYNC response within %s: %w", timeout, errSyncTimeout)
}

// errSyncTimeout marks a SYNC wait that ran out of time; it satisfies
// net.Error with Timeout() == true so the caller's retry logic treats it like
// any other UDP timeout.
var errSyncTimeout error = syncTimeoutError{}

type syncTimeoutError struct{}

func (syncTimeoutError) Error() string   { return "timeout waiting for PTCP SYNC" }
func (syncTimeoutError) Timeout() bool   { return true }
func (syncTimeoutError) Temporary() bool { return true }

func firstHex(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return hex.EncodeToString(b)
}
