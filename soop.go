package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type LiveInfo struct {
	StreamerID   string
	StreamerNick string
	Title        string
	ChatNo       string
	ChatDomain   string
	ChatPort     int
	ViewerCount  int
}

type SoopCallbacks struct {
	OnStatus   func(string, bool)
	OnChat     func(ChatEvent)
	OnDonation func(DonationEvent)
	OnRawError func(error)
}

type SoopClient struct {
	httpClient *http.Client
	sessionSeq atomic.Int64
}

func NewSoopClient() *SoopClient {
	return &SoopClient{
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("리디렉션이 너무 많습니다")
				}
				return nil
			},
		},
	}
}

func (c *SoopClient) FetchLiveInfo(ctx context.Context, streamerID string) (LiveInfo, error) {
	endpoint := "https://live.sooplive.co.kr/afreeca/player_live_api.php?bjid=" + url.QueryEscape(streamerID)
	form := url.Values{
		"bid":         {streamerID},
		"type":        {"live"},
		"pwd":         {""},
		"player_type": {"html5"},
		"stream_type": {"common"},
		"quality":     {"HD"},
		"mode":        {"landing"},
		"from_api":    {"0"},
		"is_revive":   {"false"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return LiveInfo{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) DanzFeverTime/0.2")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", "https://play.sooplive.co.kr")
	req.Header.Set("Referer", "https://play.sooplive.co.kr/")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return LiveInfo{}, fmt.Errorf("방송 정보 요청 실패: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return LiveInfo{}, fmt.Errorf("방송 정보 요청 실패: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return LiveInfo{}, fmt.Errorf("방송 정보 읽기 실패: %w", err)
	}

	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return LiveInfo{}, fmt.Errorf("방송 정보 JSON 해석 실패: %w", err)
	}
	channel, ok := root["CHANNEL"].(map[string]any)
	if !ok {
		return LiveInfo{}, errors.New("SOOP 응답에 CHANNEL 정보가 없습니다")
	}

	result := mapInt(channel, "RESULT")
	if result == 0 {
		return LiveInfo{}, errors.New("현재 방송 중이 아니거나 채팅에 연결할 수 없습니다")
	}

	chatPort, err := strconv.Atoi(mapString(channel, "CHPT"))
	if err != nil {
		return LiveInfo{}, errors.New("채팅 포트 정보가 올바르지 않습니다")
	}
	info := LiveInfo{
		StreamerID:   firstNonEmpty(mapString(channel, "BJID"), streamerID),
		StreamerNick: mapString(channel, "BJNICK"),
		Title:        mapString(channel, "TITLE"),
		ChatNo:       mapString(channel, "CHATNO"),
		ChatDomain:   strings.ToLower(mapString(channel, "CHDOMAIN")),
		ChatPort:     chatPort + 1,
		ViewerCount:  mapInt(channel, "CTUSER"),
	}
	if info.ChatNo == "" || info.ChatDomain == "" || info.ChatPort <= 1 {
		return LiveInfo{}, errors.New("채팅 서버 정보가 비어 있습니다")
	}
	return info, nil
}

func mapString(m map[string]any, key string) string {
	value, ok := m[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func mapInt(m map[string]any, key string) int {
	value := mapString(m, key)
	n, _ := strconv.Atoi(value)
	return n
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func (c *SoopClient) Run(ctx context.Context, streamerID string, callbacks SoopCallbacks) {
	reconnectAttempt := 0
	for {
		select {
		case <-ctx.Done():
			if callbacks.OnStatus != nil {
				callbacks.OnStatus("연결 해제됨", false)
			}
			return
		default:
		}

		if callbacks.OnStatus != nil {
			if reconnectAttempt == 0 {
				callbacks.OnStatus("방송 정보를 확인하는 중...", false)
			} else {
				callbacks.OnStatus(fmt.Sprintf("재연결 중... (%d)", reconnectAttempt), false)
			}
		}

		info, err := c.FetchLiveInfo(ctx, streamerID)
		if err == nil {
			err = c.runOneSession(ctx, info, callbacks)
		}
		if ctx.Err() != nil {
			if callbacks.OnStatus != nil {
				callbacks.OnStatus("연결 해제됨", false)
			}
			return
		}
		if err != nil && callbacks.OnRawError != nil {
			callbacks.OnRawError(err)
		}
		reconnectAttempt++
		if callbacks.OnStatus != nil {
			callbacks.OnStatus("연결이 끊겼습니다. 5초 뒤 재연결합니다.", false)
		}

		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *SoopClient) runOneSession(ctx context.Context, info LiveInfo, callbacks SoopCallbacks) error {
	requestPath := "/Websocket/" + url.PathEscape(info.StreamerID)
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, err := dialWebSocket(dialCtx, info.ChatDomain, info.ChatPort, requestPath)
	cancel()
	if err != nil {
		return err
	}
	defer ws.Close()
	go func() {
		<-ctx.Done()
		_ = ws.Close()
	}()

	if err := ws.sendBinary(connectPacket()); err != nil {
		return fmt.Errorf("채팅 연결 패킷 전송 실패: %w", err)
	}
	if callbacks.OnStatus != nil {
		name := firstNonEmpty(info.StreamerNick, info.StreamerID)
		callbacks.OnStatus(fmt.Sprintf("%s 방송 채팅 입장 중...", name), false)
	}

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	defer sessionCancel()

	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				_ = ws.sendBinary(appPingPacket())
			}
		}
	}()

	joined := false
	for {
		message, err := ws.readMessage(sessionCtx)
		if err != nil {
			if sessionCtx.Err() != nil {
				return sessionCtx.Err()
			}
			return fmt.Errorf("채팅 수신 종료: %w", err)
		}

		packets := splitSoopPackets(message)
		for _, packet := range packets {
			switch packet.Type {
			case packetPing:
				_ = ws.sendBinary(appPingPacket())
			case packetConnect:
				if err := ws.sendBinary(joinPacket(info.ChatNo)); err != nil {
					return fmt.Errorf("채팅방 입장 패킷 전송 실패: %w", err)
				}
			case packetEnterRoom:
				if !joined {
					joined = true
					c.sessionSeq.Add(1)
					if callbacks.OnStatus != nil {
						name := firstNonEmpty(info.StreamerNick, info.StreamerID)
						callbacks.OnStatus(fmt.Sprintf("%s 방송 실시간 연결됨", name), true)
					}
				}
			case packetChat:
				if event, ok := parseChatPacket(packet); ok && callbacks.OnChat != nil {
					callbacks.OnChat(event)
				}
			case packetTextDonate, packetVideoDonate, packetAdDonate:
				if event, ok := parseDonationPacket(packet); ok && callbacks.OnDonation != nil {
					callbacks.OnDonation(event)
				}
			}
		}
	}
}
