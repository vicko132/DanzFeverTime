package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed overlay
var embeddedOverlay embed.FS

type ChatStat struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Count    int64  `json:"count"`
}

type Config struct {
	SchemaVersion   int                  `json:"schemaVersion"`
	StreamerInput   string               `json:"streamerInput"`
	Mode            string               `json:"mode"`
	Threshold       int64                `json:"threshold"`
	DurationSeconds int                  `json:"durationSeconds"`
	CurrentCount    int64                `json:"currentCount"`
	LastDate        string               `json:"lastDate"`
	Missions        []string             `json:"missions"`
	FrameAsset      string               `json:"frameAsset"`
	BackgroundAsset string               `json:"backgroundAsset"`
	SoundAsset      string               `json:"soundAsset"`
	ChatStats       map[string]*ChatStat `json:"chatStats"`
}

func defaultConfig() Config {
	return Config{
		SchemaVersion:   2,
		Mode:            "amount",
		Threshold:       1000,
		DurationSeconds: 15,
		LastDate:        time.Now().Format("2006-01-02"),
		Missions: []string{
			"귀엽게!", "윙크!", "볼빵빵!", "브이!",
			"손하트!", "고양이 포즈!", "활짝 웃기!", "멋지게!",
		},
		FrameAsset:      "assets/frames/default-frame.png",
		BackgroundAsset: "assets/backgrounds/default-background.png",
		SoundAsset:      "assets/sounds/default-fever.wav",
		ChatStats:       map[string]*ChatStat{},
	}
}

type AppState struct {
	mu sync.Mutex

	config  Config
	dataDir string

	status       string
	connected    bool
	feverRunning bool
	queueCount   int
	lastDonation string
	lastMessage  string
	dirty        bool

	notify func()
}

type StateSnapshot struct {
	Config       Config
	Status       string
	Connected    bool
	FeverRunning bool
	QueueCount   int
	LastDonation string
	LastMessage  string
	TopChatters  []ChatStat
	OverlayPath  string
}

func NewAppState(notify func()) (*AppState, error) {
	dataDir, err := appDataDirectory()
	if err != nil {
		return nil, err
	}
	state := &AppState{
		dataDir: dataDir,
		status:  "연결 안 됨",
		notify:  notify,
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := state.installOverlay(); err != nil {
		return nil, err
	}
	if err := state.loadConfig(); err != nil {
		state.config = defaultConfig()
		state.dirty = true
		state.lastMessage = "설정 복구: " + err.Error()
		_ = state.saveConfigLocked()
	}
	state.resetDailyIfNeededLocked()
	if err := state.writeOverlayState(false, "", 0); err != nil {
		state.lastMessage = "오버레이 초기화 실패: " + err.Error()
	}
	return state, nil
}

func appDataDirectory() (string, error) {
	base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(base, "DanzFeverTime", "v0.2"), nil
}

func (a *AppState) configPath() string {
	return filepath.Join(a.dataDir, "settings.json")
}

func (a *AppState) overlayDir() string {
	return filepath.Join(a.dataDir, "Overlay")
}

func (a *AppState) OverlayIndexPath() string {
	return filepath.Join(a.overlayDir(), "index.html")
}

func (a *AppState) installOverlay() error {
	return fs.WalkDir(embeddedOverlay, "overlay", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel("overlay", p)
		if err != nil || relative == "." {
			return err
		}
		target := filepath.Join(a.overlayDir(), filepath.FromSlash(relative))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := embeddedOverlay.ReadFile(p)
		if err != nil {
			return err
		}
		// state.js는 런타임 상태이므로 기존 파일을 덮어써도 된다.
		return atomicWriteFile(target, data, 0o644)
	})
}

func (a *AppState) loadConfig() error {
	data, err := os.ReadFile(a.configPath())
	if errors.Is(err, os.ErrNotExist) {
		a.config = defaultConfig()
		return a.saveConfigLocked()
	}
	if err != nil {
		return err
	}

	config := defaultConfig()
	if err := json.Unmarshal(data, &config); err != nil {
		backup := a.configPath() + ".broken-" + time.Now().Format("20060102-150405")
		_ = os.Rename(a.configPath(), backup)
		return fmt.Errorf("손상된 설정을 백업했습니다")
	}
	if config.Threshold < 1 {
		config.Threshold = 1000
	}
	if config.DurationSeconds < 3 || config.DurationSeconds > 300 {
		config.DurationSeconds = 15
	}
	if config.Mode != "amount" && config.Mode != "alerts" {
		config.Mode = "amount"
	}
	if len(config.Missions) == 0 {
		config.Missions = defaultConfig().Missions
	}
	if config.ChatStats == nil {
		config.ChatStats = map[string]*ChatStat{}
	}
	a.config = config
	return nil
}

func (a *AppState) Save() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveConfigLocked()
}

func (a *AppState) saveConfigLocked() error {
	a.config.SchemaVersion = 2
	a.dirty = false
	data, err := json.MarshalIndent(a.config, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(a.configPath(), data, 0o600)
}

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, mode); err != nil {
		return err
	}
	if file, err := os.OpenFile(temp, os.O_RDWR, mode); err == nil {
		_ = file.Sync()
		_ = file.Close()
	}
	_ = os.Remove(path)
	return os.Rename(temp, path)
}

func (a *AppState) StartPersistence(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = a.Save()
				return
			case <-ticker.C:
				a.mu.Lock()
				if a.dirty {
					_ = a.saveConfigLocked()
				}
				a.mu.Unlock()
			}
		}
	}()
}

func (a *AppState) UpdateSettings(streamerInput, mode string, threshold int64, duration int, missionsText string) error {
	if _, err := normalizeStreamerID(streamerInput); err != nil {
		return err
	}
	if mode != "amount" && mode != "alerts" {
		return errors.New("발동 모드를 선택해 주세요")
	}
	if threshold < 1 || threshold > 1000000000 {
		return errors.New("목표값은 1~1,000,000,000 범위여야 합니다")
	}
	if duration < 3 || duration > 300 {
		return errors.New("피버타임 시간은 3~300초 범위여야 합니다")
	}
	missions := parseMissions(missionsText)
	if len(missions) == 0 {
		return errors.New("포즈 문구를 하나 이상 입력해 주세요")
	}

	a.mu.Lock()
	a.config.StreamerInput = strings.TrimSpace(streamerInput)
	a.config.Mode = mode
	a.config.Threshold = threshold
	a.config.DurationSeconds = duration
	a.config.Missions = missions
	a.dirty = true
	err := a.saveConfigLocked()
	a.mu.Unlock()
	a.signal()
	return err
}

func parseMissions(text string) []string {
	raw := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	})
	seen := map[string]bool{}
	var result []string
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		runes := []rune(item)
		if len(runes) > 50 {
			item = string(runes[:50])
		}
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
		if len(result) >= 100 {
			break
		}
	}
	return result
}

func (a *AppState) Snapshot() StateSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetDailyIfNeededLocked()

	configCopy := a.config
	configCopy.Missions = append([]string(nil), a.config.Missions...)
	configCopy.ChatStats = nil

	stats := make([]ChatStat, 0, len(a.config.ChatStats))
	for _, stat := range a.config.ChatStats {
		stats = append(stats, *stat)
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].Count == stats[j].Count {
			return stats[i].Username < stats[j].Username
		}
		return stats[i].Count > stats[j].Count
	})
	if len(stats) > 10 {
		stats = stats[:10]
	}

	return StateSnapshot{
		Config:       configCopy,
		Status:       a.status,
		Connected:    a.connected,
		FeverRunning: a.feverRunning,
		QueueCount:   a.queueCount,
		LastDonation: a.lastDonation,
		LastMessage:  a.lastMessage,
		TopChatters:  stats,
		OverlayPath:  a.OverlayIndexPath(),
	}
}

func (a *AppState) SetConnectionStatus(message string, connected bool) {
	a.mu.Lock()
	a.status = message
	a.connected = connected
	a.mu.Unlock()
	a.signal()
}

func (a *AppState) SetError(err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	a.lastMessage = err.Error()
	a.mu.Unlock()
	a.signal()
}

func (a *AppState) HandleChat(event ChatEvent) {
	a.mu.Lock()
	a.resetDailyIfNeededLocked()
	key := strings.TrimSpace(event.UserID)
	if key == "" {
		key = strings.TrimSpace(event.Username)
	}
	if key != "" {
		stat, ok := a.config.ChatStats[key]
		if !ok {
			stat = &ChatStat{UserID: key}
			a.config.ChatStats[key] = stat
		}
		stat.Username = firstNonEmpty(strings.TrimSpace(event.Username), key)
		stat.Count++
		a.dirty = true
	}
	a.mu.Unlock()
	a.signal()
}

func (a *AppState) HandleDonation(event DonationEvent) {
	a.mu.Lock()
	a.resetDailyIfNeededLocked()

	increment := event.Amount
	if a.config.Mode == "alerts" {
		increment = 1
	}
	if increment <= 0 {
		a.mu.Unlock()
		return
	}

	decision := applyDonationCounter(
		a.config.CurrentCount,
		a.config.Threshold,
		increment,
		a.feverRunning,
		a.queueCount,
		3)
	a.config.CurrentCount = decision.Current
	a.queueCount = decision.QueueCount
	a.lastDonation = fmt.Sprintf("%s님 별풍선 %d개", firstNonEmpty(event.Username, "익명"), event.Amount)
	a.lastMessage = "실시간 후원 알림을 받았습니다."
	a.dirty = true

	shouldStart := decision.StartNow
	if shouldStart {
		a.feverRunning = true
	} else if a.feverRunning && a.queueCount > 0 {
		a.lastMessage = fmt.Sprintf("피버타임 대기열 %d / 3", a.queueCount)
	}
	a.mu.Unlock()
	a.signal()

	if shouldStart {
		go a.runFever(false)
	}
}

func (a *AppState) AddTestDonation(amount int64) {
	a.HandleDonation(DonationEvent{
		DonorID:   "local-test",
		Username:  "테스트 시청자",
		Amount:    amount,
		EventType: "TEST",
	})
}

func (a *AppState) PreviewFever() {
	a.mu.Lock()
	if a.feverRunning {
		a.lastMessage = "이미 피버타임이 실행 중입니다."
		a.mu.Unlock()
		a.signal()
		return
	}
	a.feverRunning = true
	a.mu.Unlock()
	a.signal()
	go a.runFever(true)
}

func (a *AppState) runFever(preview bool) {
	a.mu.Lock()
	duration := a.config.DurationSeconds
	missions := append([]string(nil), a.config.Missions...)
	a.mu.Unlock()

	mission := "자유 포즈!"
	if len(missions) > 0 {
		mission = missions[rand.Intn(len(missions))]
	}
	if err := a.writeOverlayState(true, mission, duration); err != nil {
		a.SetError(fmt.Errorf("오버레이 실행 실패: %w", err))
	}

	timer := time.NewTimer(time.Duration(duration) * time.Second)
	<-timer.C
	_ = a.writeOverlayState(false, "", 0)

	a.mu.Lock()
	a.feverRunning = false
	next := a.queueCount > 0
	if next {
		a.queueCount--
		a.feverRunning = true
	}
	if preview {
		a.lastMessage = "피버타임 미리보기가 끝났습니다."
	} else {
		a.lastMessage = "피버타임이 끝났습니다."
	}
	a.mu.Unlock()
	a.signal()

	if next {
		a.runFever(false)
	}
}

type overlayState struct {
	SchemaVersion        int     `json:"schemaVersion"`
	InstanceID           string  `json:"instanceId"`
	Active               bool    `json:"active"`
	MissionText          string  `json:"missionText"`
	DurationMilliseconds int     `json:"durationMilliseconds"`
	FramePath            string  `json:"framePath"`
	BackgroundPath       string  `json:"backgroundPath"`
	SoundPath            string  `json:"soundPath"`
	SoundVolume          float64 `json:"soundVolume"`
}

func (a *AppState) writeOverlayState(active bool, mission string, duration int) error {
	a.mu.Lock()
	state := overlayState{
		SchemaVersion:        2,
		InstanceID:           fmt.Sprintf("%d-%d", time.Now().UnixNano(), rand.Int63()),
		Active:               active,
		MissionText:          mission,
		DurationMilliseconds: duration * 1000,
		FramePath:            filepath.ToSlash(a.config.FrameAsset),
		BackgroundPath:       filepath.ToSlash(a.config.BackgroundAsset),
		SoundPath:            filepath.ToSlash(a.config.SoundAsset),
		SoundVolume:          0.75,
	}
	a.mu.Unlock()

	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	script := append([]byte("window.DanzFeverState = "), data...)
	script = append(script, []byte(";\n")...)
	return atomicWriteFile(filepath.Join(a.overlayDir(), "state.js"), script, 0o644)
}

func (a *AppState) ResetCount() {
	a.mu.Lock()
	a.config.CurrentCount = 0
	a.queueCount = 0
	a.lastMessage = "누적값을 초기화했습니다."
	a.dirty = true
	a.mu.Unlock()
	a.signal()
}

func (a *AppState) ResetRanking() {
	a.mu.Lock()
	a.config.ChatStats = map[string]*ChatStat{}
	a.config.LastDate = time.Now().Format("2006-01-02")
	a.lastMessage = "오늘의 채팅 순위를 초기화했습니다."
	a.dirty = true
	a.mu.Unlock()
	a.signal()
}

func (a *AppState) resetDailyIfNeededLocked() {
	today := time.Now().Format("2006-01-02")
	if a.config.LastDate != today {
		a.config.LastDate = today
		a.config.ChatStats = map[string]*ChatStat{}
		a.dirty = true
	}
}

func (a *AppState) CopyAsset(kind, source string) (string, error) {
	ext := strings.ToLower(filepath.Ext(source))
	allowed := map[string]map[string]bool{
		"frames":      {".png": true, ".jpg": true, ".jpeg": true},
		"backgrounds": {".png": true, ".jpg": true, ".jpeg": true},
		"sounds":      {".wav": true, ".mp3": true},
	}
	if !allowed[kind][ext] {
		return "", errors.New("지원하지 않는 파일 형식입니다")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	limit := 20 * 1024 * 1024
	if kind != "sounds" {
		limit = 10 * 1024 * 1024
	}
	if len(data) > limit {
		return "", errors.New("파일 용량이 너무 큽니다")
	}

	sum := sha256.Sum256(data)
	name := kind[:len(kind)-1] + "_" + hex.EncodeToString(sum[:6]) + ext
	relative := filepath.ToSlash(filepath.Join("assets", kind, name))
	target := filepath.Join(a.overlayDir(), filepath.FromSlash(relative))
	if err := atomicWriteFile(target, data, 0o644); err != nil {
		return "", err
	}

	a.mu.Lock()
	switch kind {
	case "frames":
		a.config.FrameAsset = relative
	case "backgrounds":
		a.config.BackgroundAsset = relative
	case "sounds":
		a.config.SoundAsset = relative
	}
	a.dirty = true
	err = a.saveConfigLocked()
	a.mu.Unlock()
	a.signal()
	return relative, err
}

func (a *AppState) signal() {
	if a.notify != nil {
		a.notify()
	}
}
