package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
)

const (
	soopStarter   = "\x1b\t"
	soopSeparator = "\f"

	packetPing        = "0000"
	packetConnect     = "0001"
	packetEnterRoom   = "0002"
	packetChat        = "0005"
	packetTextDonate  = "0018"
	packetAdDonate    = "0087"
	packetSubscribe   = "0093"
	packetVideoDonate = "0105"
)

type ChatEvent struct {
	UserID   string
	Username string
	Message  string
}

type DonationEvent struct {
	DonorID   string
	Username  string
	Amount    int64
	EventType string
}

func normalizeStreamerID(input string) (string, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return "", errors.New("SOOP 방송 아이디 또는 주소를 입력해 주세요")
	}

	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil {
			return "", errors.New("방송 주소 형식이 올바르지 않습니다")
		}
		segments := strings.FieldsFunc(path.Clean(u.Path), func(r rune) bool { return r == '/' })
		if len(segments) == 0 {
			return "", errors.New("주소에서 방송 아이디를 찾지 못했습니다")
		}
		found := false
		for i, seg := range segments {
			if strings.EqualFold(seg, "station") && i+1 < len(segments) {
				value = segments[i+1]
				found = true
				break
			}
		}
		if !found {
			host := strings.ToLower(u.Hostname())
			if strings.HasPrefix(host, "play.") || strings.HasPrefix(host, "ch.") {
				value = segments[0]
			} else {
				value = segments[len(segments)-1]
			}
		}
	}

	value = strings.TrimSpace(strings.Trim(value, "/"))
	if q := strings.IndexByte(value, '?'); q >= 0 {
		value = value[:q]
	}
	if h := strings.IndexByte(value, '#'); h >= 0 {
		value = value[:h]
	}

	if len(value) < 2 || len(value) > 64 {
		return "", errors.New("방송 아이디 길이가 올바르지 않습니다")
	}
	for _, r := range value {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-') {
			return "", errors.New("방송 아이디에는 영문, 숫자, _, -만 사용할 수 있습니다")
		}
	}
	return value, nil
}

func buildSoopPacket(packetType, payload string) []byte {
	length := len([]byte(payload))
	header := fmt.Sprintf("%s%s%06d00", soopStarter, packetType, length)
	return append([]byte(header), []byte(payload)...)
}

func connectPacket() []byte {
	return buildSoopPacket(packetConnect, soopSeparator+soopSeparator+soopSeparator+"16"+soopSeparator)
}

func joinPacket(chatNo string) []byte {
	return buildSoopPacket(packetEnterRoom, soopSeparator+chatNo+strings.Repeat(soopSeparator, 5))
}

func appPingPacket() []byte {
	return buildSoopPacket(packetPing, soopSeparator)
}

type soopPacket struct {
	Type string
	Raw  []byte
}

func splitSoopPackets(data []byte) []soopPacket {
	var packets []soopPacket
	for len(data) >= 14 {
		start := bytes.Index(data, []byte(soopStarter))
		if start < 0 {
			break
		}
		if start > 0 {
			data = data[start:]
		}
		if len(data) < 14 {
			break
		}
		packetType := string(data[2:6])
		payloadLen, err := strconv.Atoi(string(data[6:12]))
		if err != nil || payloadLen < 0 {
			data = data[2:]
			continue
		}
		total := 14 + payloadLen
		if len(data) < total {
			break
		}
		raw := append([]byte(nil), data[:total]...)
		packets = append(packets, soopPacket{Type: packetType, Raw: raw})
		data = data[total:]
	}
	return packets
}

func splitFields(raw []byte) []string {
	return strings.Split(string(raw), soopSeparator)
}

func parseChatPacket(packet soopPacket) (ChatEvent, bool) {
	if packet.Type != packetChat {
		return ChatEvent{}, false
	}
	parts := splitFields(packet.Raw)
	if len(parts) <= 6 {
		return ChatEvent{}, false
	}
	event := ChatEvent{
		Message:  strings.TrimSpace(parts[1]),
		UserID:   strings.TrimSpace(parts[2]),
		Username: strings.TrimSpace(parts[6]),
	}
	if event.UserID == "" {
		event.UserID = event.Username
	}
	if event.Username == "" {
		event.Username = event.UserID
	}
	return event, event.UserID != "" && event.Message != ""
}

func parseDonationPacket(packet soopPacket) (DonationEvent, bool) {
	parts := splitFields(packet.Raw)
	var donorID, username, amountText string

	switch packet.Type {
	case packetTextDonate:
		if len(parts) <= 5 {
			return DonationEvent{}, false
		}
		donorID, username, amountText = parts[2], parts[3], parts[4]
	case packetVideoDonate:
		if len(parts) <= 6 {
			return DonationEvent{}, false
		}
		donorID, username, amountText = parts[3], parts[4], parts[5]
	case packetAdDonate:
		if len(parts) <= 11 {
			return DonationEvent{}, false
		}
		donorID, username, amountText = parts[3], parts[4], parts[10]
	default:
		return DonationEvent{}, false
	}

	amount, err := strconv.ParseInt(strings.TrimSpace(amountText), 10, 64)
	if err != nil || amount <= 0 {
		return DonationEvent{}, false
	}
	donorID = strings.TrimSpace(donorID)
	username = strings.TrimSpace(username)
	if donorID == "" {
		donorID = username
	}
	if username == "" {
		username = donorID
	}
	return DonationEvent{
		DonorID:   donorID,
		Username:  username,
		Amount:    amount,
		EventType: packet.Type,
	}, true
}
