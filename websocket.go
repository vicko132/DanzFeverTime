package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type wsConn struct {
	conn    net.Conn
	reader  *bufio.Reader
	writeMu sync.Mutex
}

func dialWebSocket(ctx context.Context, domain string, port int, requestPath string) (*wsConn, error) {
	if domain == "" || port < 1 || port > 65535 {
		return nil, errors.New("채팅 서버 주소가 올바르지 않습니다")
	}

	dialer := &net.Dialer{Timeout: 12 * time.Second}
	raw, err := tls.DialWithDialer(dialer, "tcp", fmt.Sprintf("%s:%d", domain, port), &tls.Config{
		ServerName: domain,
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return nil, fmt.Errorf("채팅 TLS 연결 실패: %w", err)
	}

	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		_ = raw.SetDeadline(deadline)
	} else {
		_ = raw.SetDeadline(time.Now().Add(15 * time.Second))
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		raw.Close()
		return nil, fmt.Errorf("WebSocket 키 생성 실패: %w", err)
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)

	request := fmt.Sprintf(
		"GET %s HTTP/1.1\r\n"+
			"Host: %s:%d\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: %s\r\n"+
			"Sec-WebSocket-Version: 13\r\n"+
			"Sec-WebSocket-Protocol: chat\r\n"+
			"User-Agent: DanzFeverTime/0.2\r\n\r\n",
		requestPath, domain, port, key)

	if _, err := io.WriteString(raw, request); err != nil {
		raw.Close()
		return nil, fmt.Errorf("WebSocket 요청 전송 실패: %w", err)
	}

	reader := bufio.NewReader(raw)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		raw.Close()
		return nil, fmt.Errorf("WebSocket 응답 해석 실패: %w", err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		_ = response.Body.Close()
		raw.Close()
		return nil, fmt.Errorf("WebSocket 연결 거부: HTTP %d", response.StatusCode)
	}

	expected := websocketAccept(key)
	actual := strings.TrimSpace(response.Header.Get("Sec-WebSocket-Accept"))
	if actual != expected {
		raw.Close()
		return nil, errors.New("WebSocket 서버 검증에 실패했습니다")
	}
	if protocol := response.Header.Get("Sec-WebSocket-Protocol"); protocol != "" && !strings.EqualFold(protocol, "chat") {
		raw.Close()
		return nil, fmt.Errorf("지원하지 않는 WebSocket 프로토콜: %s", protocol)
	}

	_ = raw.SetDeadline(time.Time{})
	return &wsConn{conn: raw, reader: reader}, nil
}

func websocketAccept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func (w *wsConn) Close() error {
	if w == nil || w.conn == nil {
		return nil
	}
	_ = w.writeFrame(0x8, []byte{})
	return w.conn.Close()
}

func (w *wsConn) sendBinary(payload []byte) error {
	return w.writeFrame(0x2, payload)
}

func (w *wsConn) sendPong(payload []byte) error {
	return w.writeFrame(0xA, payload)
}

func (w *wsConn) writeFrame(opcode byte, payload []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	if len(payload) > 16*1024*1024 {
		return errors.New("WebSocket 전송 데이터가 너무 큽니다")
	}

	var header []byte
	first := byte(0x80) | (opcode & 0x0F)
	length := len(payload)
	switch {
	case length < 126:
		header = []byte{first, byte(length) | 0x80}
	case length <= 65535:
		header = make([]byte, 4)
		header[0] = first
		header[1] = 126 | 0x80
		binary.BigEndian.PutUint16(header[2:], uint16(length))
	default:
		header = make([]byte, 10)
		header[0] = first
		header[1] = 127 | 0x80
		binary.BigEndian.PutUint64(header[2:], uint64(length))
	}

	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
	masked := make([]byte, len(payload))
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}

	if _, err := w.conn.Write(header); err != nil {
		return err
	}
	if _, err := w.conn.Write(mask); err != nil {
		return err
	}
	_, err := w.conn.Write(masked)
	return err
}

func (w *wsConn) readMessage(ctx context.Context) ([]byte, error) {
	var message []byte
	var currentOpcode byte

	for {
		if deadline, ok := ctx.Deadline(); ok {
			_ = w.conn.SetReadDeadline(deadline)
		} else {
			_ = w.conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		}

		header := make([]byte, 2)
		if _, err := io.ReadFull(w.reader, header); err != nil {
			return nil, err
		}
		fin := header[0]&0x80 != 0
		opcode := header[0] & 0x0F
		masked := header[1]&0x80 != 0
		length := uint64(header[1] & 0x7F)

		switch length {
		case 126:
			buf := make([]byte, 2)
			if _, err := io.ReadFull(w.reader, buf); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(buf))
		case 127:
			buf := make([]byte, 8)
			if _, err := io.ReadFull(w.reader, buf); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(buf)
		}
		if length > 16*1024*1024 {
			return nil, errors.New("WebSocket 수신 데이터가 너무 큽니다")
		}

		var mask []byte
		if masked {
			mask = make([]byte, 4)
			if _, err := io.ReadFull(w.reader, mask); err != nil {
				return nil, err
			}
		}

		payload := make([]byte, int(length))
		if _, err := io.ReadFull(w.reader, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}

		switch opcode {
		case 0x8:
			return nil, io.EOF
		case 0x9:
			if err := w.sendPong(payload); err != nil {
				return nil, err
			}
			continue
		case 0xA:
			continue
		case 0x1, 0x2:
			currentOpcode = opcode
			message = append(message[:0], payload...)
		case 0x0:
			if currentOpcode == 0 {
				continue
			}
			message = append(message, payload...)
		default:
			continue
		}

		if fin && currentOpcode != 0 {
			_ = w.conn.SetReadDeadline(time.Time{})
			return append([]byte(nil), message...), nil
		}
	}
}
