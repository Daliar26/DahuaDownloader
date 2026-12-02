package dh

import (
	"fmt"
	"time"
)

// relayChannelReplyWait bounds how long the handshake waits for the main
// server's reply to the relay-channel request.
const relayChannelReplyWait = 1500 * time.Millisecond

// consumeRelayChannelReply takes the main server's answer to /relay-channel off
// the socket, best effort.
//
// It is not needed for correctness: UDPClient.Recv already drops datagrams that
// do not come from the current remote address, so a late main-server reply can
// never be mistaken for agent traffic after Connect(agent). Its only value is
// failing fast when the server explicitly rejects the request.
//
// It must never block the handshake. The 2026-11-28 and 2026-11-30 hardware
// logs show complete handshakes that did not read this reply at all, so there
// is no evidence the server always sends one; a blocking read with the default
// 20 s timeout would turn "no reply" into a failed connection. Hence the short
// wait, and timeouts, read errors and unparsable replies are all non-fatal.
func consumeRelayChannelReply(client *UDPClient, wait time.Duration, trace func(string, ...any)) error {
	if trace == nil {
		trace = func(string, ...any) {}
	}
	data, err := client.ReadRaw(wait)
	if err != nil {
		trace("relay-channel: no reply within %s, continuing (%v)", wait, err)
		return nil
	}
	resp, err := ParseResponse(string(data))
	if err != nil {
		trace("relay-channel: unparsable reply len=%d first=%s, continuing", len(data), firstHex(data, 24))
		return nil
	}
	if resp.Code >= 400 {
		return fmt.Errorf("relay channel rejected: %d %s", resp.Code, resp.Status)
	}
	trace("relay-channel: reply %d %s", resp.Code, resp.Status)
	return nil
}
