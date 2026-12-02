package dh

import (
	"strings"
	"testing"
	"time"
)

// No reply at all must not fail or stall the handshake.
func TestConsumeRelayChannelReplyNoReplyIsNonFatal(t *testing.T) {
	client, _ := pair(t)
	start := time.Now()
	if err := consumeRelayChannelReply(client, 300*time.Millisecond, nil); err != nil {
		t.Fatalf("no reply must be non-fatal, got %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("waited %s, want about 300ms", d)
	}
}

func TestConsumeRelayChannelReplyAcceptsOK(t *testing.T) {
	client, agent := pair(t)
	_ = agent.Send([]byte("DHP2P/1.0 200 OK\r\nCSeq: 7\r\n\r\n<body></body>"))
	if err := consumeRelayChannelReply(client, time.Second, nil); err != nil {
		t.Fatalf("200 reply rejected: %v", err)
	}
}

// An explicit rejection still fails fast instead of waiting for the SYNC.
func TestConsumeRelayChannelReplyRejectionFailsFast(t *testing.T) {
	client, agent := pair(t)
	_ = agent.Send([]byte("DHP2P/1.0 403 Forbidden\r\n\r\n"))
	err := consumeRelayChannelReply(client, time.Second, nil)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("403 reply: err = %v, want a rejection error", err)
	}
}

func TestConsumeRelayChannelReplyIgnoresGarbage(t *testing.T) {
	client, agent := pair(t)
	_ = agent.Send([]byte("\x00\x01 not an http-like reply"))
	if err := consumeRelayChannelReply(client, time.Second, nil); err != nil {
		t.Fatalf("garbage must be non-fatal, got %v", err)
	}
}
