package main

import (
	"testing"
)

func TestNormalizeStreamerID(t *testing.T) {
	cases := map[string]string{
		"sample_id": "sample_id",
		"https://www.sooplive.co.kr/station/sample_id":   "sample_id",
		"https://play.sooplive.co.kr/sample_id?from=web": "sample_id",
		"https://play.sooplive.co.kr/sample_id/123456":   "sample_id",
	}
	for input, expected := range cases {
		actual, err := normalizeStreamerID(input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if actual != expected {
			t.Fatalf("%q: got %q, want %q", input, actual, expected)
		}
	}
}

func TestPacketRoundTrip(t *testing.T) {
	payload := "\fhello\fuser1\fx\fx\fx\f닉네임\f"
	raw := buildSoopPacket(packetChat, payload)
	packets := splitSoopPackets(raw)
	if len(packets) != 1 {
		t.Fatalf("packet count: %d", len(packets))
	}
	event, ok := parseChatPacket(packets[0])
	if !ok {
		t.Fatal("chat packet was not parsed")
	}
	if event.UserID != "user1" || event.Username != "닉네임" || event.Message != "hello" {
		t.Fatalf("unexpected chat event: %#v", event)
	}
}

func TestDonationParsing(t *testing.T) {
	tests := []struct {
		packetType string
		payload    string
	}{
		{packetTextDonate, "\fbj\fuser1\f후원자\f199\f3\f"},
		{packetVideoDonate, "\fx\fbj\fuser1\f후원자\f199\f3\f"},
		{packetAdDonate, "\fx\fbj\fuser1\f후원자\fa\fb\fc\fd\fe\f199\f3\f"},
	}
	for _, tc := range tests {
		packet := splitSoopPackets(buildSoopPacket(tc.packetType, tc.payload))[0]
		event, ok := parseDonationPacket(packet)
		if !ok {
			t.Fatalf("%s not parsed", tc.packetType)
		}
		if event.Amount != 199 || event.DonorID != "user1" || event.Username != "후원자" {
			t.Fatalf("%s: %#v", tc.packetType, event)
		}
	}
}

func TestCounterOneDonationTriggersAtMostOnce(t *testing.T) {
	decision := applyDonationCounter(0, 1000, 5000, false, 0, 3)
	if !decision.StartNow {
		t.Fatal("expected immediate start")
	}
	if decision.Current != 4000 {
		t.Fatalf("current = %d, want 4000", decision.Current)
	}
	if decision.QueueCount != 0 {
		t.Fatalf("queue = %d, want 0", decision.QueueCount)
	}
}

func TestCounterQueueLimit(t *testing.T) {
	decision := applyDonationCounter(900, 1000, 100, true, 2, 3)
	if decision.QueueCount != 3 || decision.Current != 0 {
		t.Fatalf("unexpected decision: %#v", decision)
	}
	decision = applyDonationCounter(900, 1000, 100, true, 3, 3)
	if decision.QueueCount != 3 || decision.Current != 1000 {
		t.Fatalf("full queue should preserve count: %#v", decision)
	}
}

func TestAlertModeSemantics(t *testing.T) {
	current := int64(0)
	for i := 0; i < 9; i++ {
		decision := applyDonationCounter(current, 10, 1, false, 0, 3)
		current = decision.Current
		if decision.StartNow {
			t.Fatalf("started early at %d", i+1)
		}
	}
	decision := applyDonationCounter(current, 10, 1, false, 0, 3)
	if !decision.StartNow || decision.Current != 0 {
		t.Fatalf("10th alert: %#v", decision)
	}
}
