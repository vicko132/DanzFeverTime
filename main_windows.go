//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	WS_OVERLAPPED  = 0x00000000
	WS_CAPTION     = 0x00C00000
	WS_SYSMENU     = 0x00080000
	WS_MINIMIZEBOX = 0x00020000
	WS_CHILD       = 0x40000000
	WS_VISIBLE     = 0x10000000
	WS_BORDER      = 0x00800000
	WS_TABSTOP     = 0x00010000
	WS_VSCROLL     = 0x00200000

	ES_AUTOHSCROLL = 0x0080
	ES_MULTILINE   = 0x0004
	ES_AUTOVSCROLL = 0x0040
	ES_READONLY    = 0x0800
	ES_WANTRETURN  = 0x1000

	BS_PUSHBUTTON    = 0x00000000
	BS_DEFPUSHBUTTON = 0x00000001

	CBS_DROPDOWNLIST = 0x0003

	WM_CREATE     = 0x0001
	WM_DESTROY    = 0x0002
	WM_CLOSE      = 0x0010
	WM_COMMAND    = 0x0111
	WM_SETFONT    = 0x0030
	WM_SETICON    = 0x0080
	WM_APP        = 0x8000
	WM_APP_UPDATE = WM_APP + 1

	SW_SHOW       = 5
	SW_SHOWNORMAL = 1

	CW_USEDEFAULT = 0x80000000

	COLOR_WINDOW = 5

	MB_OK              = 0x00000000
	MB_ICONERROR       = 0x00000010
	MB_ICONINFORMATION = 0x00000040

	CB_ADDSTRING = 0x0143
	CB_GETCURSEL = 0x0147
	CB_SETCURSEL = 0x014E

	ICON_SMALL = 0
	ICON_BIG   = 1

	IMAGE_ICON      = 1
	LR_LOADFROMFILE = 0x0010
	LR_DEFAULTSIZE  = 0x0040

	OFN_FILEMUSTEXIST = 0x00001000
	OFN_PATHMUSTEXIST = 0x00000800
	OFN_EXPLORER      = 0x00080000
	OFN_NOCHANGEDIR   = 0x00000008

	ID_STREAMER      = 1001
	ID_CONNECT       = 1002
	ID_DISCONNECT    = 1003
	ID_MODE          = 1004
	ID_THRESHOLD     = 1005
	ID_DURATION      = 1006
	ID_SAVE          = 1007
	ID_TEST1         = 1008
	ID_TEST100       = 1009
	ID_PREVIEW       = 1010
	ID_RESET         = 1011
	ID_OPEN_OVERLAY  = 1012
	ID_MISSIONS      = 1013
	ID_FRAME         = 1014
	ID_BACKGROUND    = 1015
	ID_SOUND         = 1016
	ID_RESET_RANKING = 1017
)

type point struct {
	X int32
	Y int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type openFilename struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")

	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procUpdateWindow       = user32.NewProc("UpdateWindow")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procPostMessageW       = user32.NewProc("PostMessageW")
	procSendMessageW       = user32.NewProc("SendMessageW")
	procSetWindowTextW     = user32.NewProc("SetWindowTextW")
	procGetWindowTextW     = user32.NewProc("GetWindowTextW")
	procGetWindowTextLen   = user32.NewProc("GetWindowTextLengthW")
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procLoadImageW         = user32.NewProc("LoadImageW")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procCreateFontW      = gdi32.NewProc("CreateFontW")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procShellExecuteW    = shell32.NewProc("ShellExecuteW")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
)

var (
	mainWindow    uintptr
	app           *AppState
	soopClient    = NewSoopClient()
	connectCancel context.CancelFunc
	rootContext   context.Context
	rootCancel    context.CancelFunc
	uiFont        uintptr
	uiControls    = map[int]uintptr{}
)

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procSetProcessDPIAware.Call()
	rootContext, rootCancel = context.WithCancel(context.Background())
	defer rootCancel()

	instance, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr("DanzFeverTimeV02Window")

	icon := loadAppIcon()
	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   syscall.NewCallback(windowProc),
		HInstance:     instance,
		HIcon:         icon,
		HCursor:       0,
		HbrBackground: COLOR_WINDOW + 1,
		LpszClassName: className,
		HIconSm:       icon,
	}
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		messageBox(0, "창 클래스를 등록하지 못했습니다: "+err.Error(), "단즈의 피버타임", MB_OK|MB_ICONERROR)
		return
	}

	style := uintptr(WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX)
	mainWindow, _, _ = procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr("단즈의 피버타임 v0.2 실시간 베타"))),
		style,
		100, 60, 980, 870,
		0, 0, instance, 0,
	)
	if mainWindow == 0 {
		messageBox(0, "프로그램 창을 만들지 못했습니다.", "단즈의 피버타임", MB_OK|MB_ICONERROR)
		return
	}
	if icon != 0 {
		procSendMessageW.Call(mainWindow, WM_SETICON, ICON_BIG, icon)
		procSendMessageW.Call(mainWindow, WM_SETICON, ICON_SMALL, icon)
	}

	procShowWindow.Call(mainWindow, SW_SHOW)
	procUpdateWindow.Call(mainWindow)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func windowProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case WM_CREATE:
		uiFont = createFont(18, "Segoe UI")
		createControls(hwnd)
		var err error
		app, err = NewAppState(func() {
			if mainWindow != 0 {
				procPostMessageW.Call(mainWindow, WM_APP_UPDATE, 0, 0)
			}
		})
		if err != nil {
			messageBox(hwnd, err.Error(), "초기화 오류", MB_OK|MB_ICONERROR)
			procPostMessageW.Call(hwnd, WM_CLOSE, 0, 0)
			return 0
		}
		app.StartPersistence(rootContext)
		initializeControls()
		updateControls()
		return 0

	case WM_COMMAND:
		id := int(wParam & 0xFFFF)
		handleCommand(hwnd, id)
		return 0

	case WM_APP_UPDATE:
		updateControls()
		return 0

	case WM_CLOSE:
		if connectCancel != nil {
			connectCancel()
			connectCancel = nil
		}
		if rootCancel != nil {
			rootCancel()
		}
		if app != nil {
			_ = app.writeOverlayState(false, "", 0)
			_ = app.Save()
		}
		procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
		return 0

	case WM_DESTROY:
		if uiFont != 0 {
			procDeleteObject.Call(uiFont)
		}
		procPostQuitMessage.Call(0)
		return 0
	}

	result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func createControls(hwnd uintptr) {
	createStatic(hwnd, "단즈의 피버타임", 28, 18, 450, 46, 30, true)
	createStatic(hwnd, "SOOP 비공식 읽기 전용 실시간 연결 베타 · 아이디와 주소는 이 PC에만 저장됩니다.", 30, 61, 880, 26, 16, false)

	createStatic(hwnd, "SOOP 방송 아이디 또는 주소", 30, 105, 280, 25, 17, true)
	createEdit(hwnd, ID_STREAMER, "", 30, 133, 590, 32, false, false)
	createButton(hwnd, ID_CONNECT, "실시간 연결", 635, 131, 135, 35, true)
	createButton(hwnd, ID_DISCONNECT, "연결 해제", 782, 131, 135, 35, false)

	createStatic(hwnd, "연결 상태", 30, 181, 120, 23, 16, true)
	createStaticID(hwnd, 2001, "연결 안 됨", 150, 179, 760, 26, 17, false)

	createStatic(hwnd, "발동 기준", 30, 224, 110, 24, 17, true)
	createCombo(hwnd, ID_MODE, 142, 219, 215, 160)
	createStatic(hwnd, "목표", 380, 224, 55, 24, 17, true)
	createEdit(hwnd, ID_THRESHOLD, "1000", 438, 219, 125, 31, false, false)
	createStatic(hwnd, "피버타임 시간(초)", 585, 224, 145, 24, 17, true)
	createEdit(hwnd, ID_DURATION, "15", 735, 219, 90, 31, false, false)
	createButton(hwnd, ID_SAVE, "설정 저장", 837, 217, 80, 35, false)

	createStatic(hwnd, "현재 누적", 30, 275, 110, 25, 17, true)
	createStaticID(hwnd, 2002, "0 / 1000", 145, 270, 260, 34, 24, true)
	createStatic(hwnd, "피버타임 상태", 430, 275, 130, 25, 17, true)
	createStaticID(hwnd, 2003, "대기 중", 565, 273, 350, 28, 18, true)

	createButton(hwnd, ID_TEST1, "테스트 +1", 30, 320, 120, 36, false)
	createButton(hwnd, ID_TEST100, "테스트 +100", 160, 320, 125, 36, false)
	createButton(hwnd, ID_PREVIEW, "피버타임 미리보기", 300, 320, 165, 36, false)
	createButton(hwnd, ID_RESET, "누적 초기화", 478, 320, 125, 36, false)
	createButton(hwnd, ID_OPEN_OVERLAY, "OBS 오버레이 폴더", 617, 320, 170, 36, false)
	createButton(hwnd, ID_RESET_RANKING, "채팅 순위 초기화", 800, 320, 130, 36, false)

	createStatic(hwnd, "포즈 문구 (쉼표 또는 줄바꿈으로 구분)", 30, 380, 360, 25, 17, true)
	createEdit(hwnd, ID_MISSIONS, "", 30, 409, 570, 110, true, false)

	createStatic(hwnd, "오늘 채팅 많이 친 사람 TOP 10", 620, 380, 300, 25, 17, true)
	createEditID(hwnd, 2004, "아직 채팅이 없습니다.", 620, 409, 310, 190, true, true)

	createStatic(hwnd, "방송 리소스", 30, 548, 160, 26, 19, true)
	createButton(hwnd, ID_FRAME, "프레임 선택", 30, 584, 130, 34, false)
	createStaticID(hwnd, 2005, "기본 프레임", 175, 587, 425, 28, 16, false)
	createButton(hwnd, ID_BACKGROUND, "배경 선택", 30, 628, 130, 34, false)
	createStaticID(hwnd, 2006, "기본 배경", 175, 631, 425, 28, 16, false)
	createButton(hwnd, ID_SOUND, "효과음 선택", 30, 672, 130, 34, false)
	createStaticID(hwnd, 2007, "기본 효과음", 175, 675, 425, 28, 16, false)

	createStatic(hwnd, "최근 후원", 620, 620, 90, 24, 17, true)
	createStaticID(hwnd, 2008, "-", 710, 619, 220, 25, 16, false)
	createStatic(hwnd, "안내", 620, 662, 60, 24, 17, true)
	createEditID(hwnd, 2009, "OBS 브라우저 소스에서 오버레이 index.html을 로컬 파일로 추가하세요.", 620, 689, 310, 85, true, true)

	createStatic(hwnd, "OBS 권장 크기: 2560 × 1440 · SOOP 아이디/주소, 채팅과 후원 데이터는 외부 서버로 전송하지 않습니다.", 30, 791, 895, 28, 15, false)
}

func initializeControls() {
	s := app.Snapshot()
	setText(uiControls[ID_STREAMER], s.Config.StreamerInput)
	setText(uiControls[ID_THRESHOLD], strconv.FormatInt(s.Config.Threshold, 10))
	setText(uiControls[ID_DURATION], strconv.Itoa(s.Config.DurationSeconds))
	setText(uiControls[ID_MISSIONS], strings.Join(s.Config.Missions, "\r\n"))

	combo := uiControls[ID_MODE]
	sendString(combo, CB_ADDSTRING, "별풍선 개수 누적")
	sendString(combo, CB_ADDSTRING, "후원 알림 횟수 누적")
	selection := uintptr(0)
	if s.Config.Mode == "alerts" {
		selection = 1
	}
	procSendMessageW.Call(combo, CB_SETCURSEL, selection, 0)
}

func updateControls() {
	if app == nil {
		return
	}
	s := app.Snapshot()
	setText(uiControls[2001], s.Status)
	setText(uiControls[2002], fmt.Sprintf("%d / %d", s.Config.CurrentCount, s.Config.Threshold))
	fever := "대기 중"
	if s.FeverRunning {
		fever = fmt.Sprintf("실행 중 · 대기열 %d / 3", s.QueueCount)
	}
	setText(uiControls[2003], fever)
	setText(uiControls[2005], s.Config.FrameAsset)
	setText(uiControls[2006], s.Config.BackgroundAsset)
	setText(uiControls[2007], s.Config.SoundAsset)
	setText(uiControls[2008], firstNonEmpty(s.LastDonation, "-"))
	setText(uiControls[2009], firstNonEmpty(s.LastMessage, "OBS 브라우저 소스에서 오버레이 index.html을 로컬 파일로 추가하세요."))

	var ranking strings.Builder
	for i, stat := range s.TopChatters {
		fmt.Fprintf(&ranking, "%d위  %s  %d회\r\n", i+1, stat.Username, stat.Count)
	}
	if ranking.Len() == 0 {
		ranking.WriteString("아직 채팅이 없습니다.")
	}
	setText(uiControls[2004], ranking.String())
}

func handleCommand(hwnd uintptr, id int) {
	if app == nil {
		return
	}
	switch id {
	case ID_CONNECT:
		if err := saveFromControls(); err != nil {
			messageBox(hwnd, err.Error(), "입력 확인", MB_OK|MB_ICONERROR)
			return
		}
		s := app.Snapshot()
		streamerID, err := normalizeStreamerID(s.Config.StreamerInput)
		if err != nil {
			messageBox(hwnd, err.Error(), "SOOP 연결", MB_OK|MB_ICONERROR)
			return
		}
		if connectCancel != nil {
			connectCancel()
		}
		var ctx context.Context
		ctx, connectCancel = context.WithCancel(rootContext)
		app.SetConnectionStatus("연결 준비 중...", false)
		go soopClient.Run(ctx, streamerID, SoopCallbacks{
			OnStatus:   app.SetConnectionStatus,
			OnChat:     app.HandleChat,
			OnDonation: app.HandleDonation,
			OnRawError: app.SetError,
		})

	case ID_DISCONNECT:
		if connectCancel != nil {
			connectCancel()
			connectCancel = nil
		}
		app.SetConnectionStatus("연결 해제됨", false)

	case ID_SAVE:
		if err := saveFromControls(); err != nil {
			messageBox(hwnd, err.Error(), "설정 저장", MB_OK|MB_ICONERROR)
		} else {
			messageBox(hwnd, "설정을 저장했습니다.", "단즈의 피버타임", MB_OK|MB_ICONINFORMATION)
		}

	case ID_TEST1:
		app.AddTestDonation(1)
	case ID_TEST100:
		app.AddTestDonation(100)
	case ID_PREVIEW:
		app.PreviewFever()
	case ID_RESET:
		app.ResetCount()
	case ID_RESET_RANKING:
		app.ResetRanking()
	case ID_OPEN_OVERLAY:
		openFolder(app.overlayDir())
	case ID_FRAME:
		if file := openFileDialog(hwnd, "프레임 이미지 선택", "이미지 파일 (*.png;*.jpg;*.jpeg)\x00*.png;*.jpg;*.jpeg\x00모든 파일 (*.*)\x00*.*\x00\x00"); file != "" {
			if _, err := app.CopyAsset("frames", file); err != nil {
				messageBox(hwnd, err.Error(), "프레임 선택", MB_OK|MB_ICONERROR)
			}
		}
	case ID_BACKGROUND:
		if file := openFileDialog(hwnd, "배경 이미지 선택", "이미지 파일 (*.png;*.jpg;*.jpeg)\x00*.png;*.jpg;*.jpeg\x00모든 파일 (*.*)\x00*.*\x00\x00"); file != "" {
			if _, err := app.CopyAsset("backgrounds", file); err != nil {
				messageBox(hwnd, err.Error(), "배경 선택", MB_OK|MB_ICONERROR)
			}
		}
	case ID_SOUND:
		if file := openFileDialog(hwnd, "효과음 선택", "오디오 파일 (*.wav;*.mp3)\x00*.wav;*.mp3\x00모든 파일 (*.*)\x00*.*\x00\x00"); file != "" {
			if _, err := app.CopyAsset("sounds", file); err != nil {
				messageBox(hwnd, err.Error(), "효과음 선택", MB_OK|MB_ICONERROR)
			}
		}
	}
}

func saveFromControls() error {
	streamerInput := getText(uiControls[ID_STREAMER])
	threshold, err := strconv.ParseInt(strings.TrimSpace(getText(uiControls[ID_THRESHOLD])), 10, 64)
	if err != nil {
		return fmt.Errorf("목표값을 숫자로 입력해 주세요")
	}
	duration, err := strconv.Atoi(strings.TrimSpace(getText(uiControls[ID_DURATION])))
	if err != nil {
		return fmt.Errorf("피버타임 시간을 숫자로 입력해 주세요")
	}
	selection, _, _ := procSendMessageW.Call(uiControls[ID_MODE], CB_GETCURSEL, 0, 0)
	mode := "amount"
	if selection == 1 {
		mode = "alerts"
	}
	return app.UpdateSettings(streamerInput, mode, threshold, duration, getText(uiControls[ID_MISSIONS]))
}

func createStatic(parent uintptr, text string, x, y, w, h, fontSize int, bold bool) uintptr {
	handle := createWindow("STATIC", text, WS_CHILD|WS_VISIBLE, 0, x, y, w, h, parent, 0)
	setControlFont(handle, fontSize, bold)
	return handle
}

func createStaticID(parent uintptr, id int, text string, x, y, w, h, fontSize int, bold bool) uintptr {
	handle := createWindow("STATIC", text, WS_CHILD|WS_VISIBLE, 0, x, y, w, h, parent, id)
	setControlFont(handle, fontSize, bold)
	uiControls[id] = handle
	return handle
}

func createEdit(parent uintptr, id int, text string, x, y, w, h int, multiline, readonly bool) uintptr {
	style := uintptr(WS_CHILD | WS_VISIBLE | WS_BORDER | WS_TABSTOP | ES_AUTOHSCROLL)
	if multiline {
		style = WS_CHILD | WS_VISIBLE | WS_BORDER | WS_TABSTOP | WS_VSCROLL | ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN
	}
	if readonly {
		style |= ES_READONLY
	}
	handle := createWindow("EDIT", text, style, 0x00000200, x, y, w, h, parent, id)
	setControlFont(handle, 17, false)
	uiControls[id] = handle
	return handle
}

func createEditID(parent uintptr, id int, text string, x, y, w, h int, multiline, readonly bool) uintptr {
	return createEdit(parent, id, text, x, y, w, h, multiline, readonly)
}

func createButton(parent uintptr, id int, text string, x, y, w, h int, primary bool) uintptr {
	style := uintptr(WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_PUSHBUTTON)
	if primary {
		style = WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_DEFPUSHBUTTON
	}
	handle := createWindow("BUTTON", text, style, 0, x, y, w, h, parent, id)
	setControlFont(handle, 16, false)
	uiControls[id] = handle
	return handle
}

func createCombo(parent uintptr, id, x, y, w, h int) uintptr {
	handle := createWindow("COMBOBOX", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|CBS_DROPDOWNLIST, 0, x, y, w, h, parent, id)
	setControlFont(handle, 16, false)
	uiControls[id] = handle
	return handle
}

func createWindow(className, text string, style, exStyle uintptr, x, y, w, h int, parent uintptr, id int) uintptr {
	instance, _, _ := procGetModuleHandleW.Call(0)
	handle, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		style,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent, uintptr(id), instance, 0,
	)
	return handle
}

func setControlFont(handle uintptr, size int, bold bool) {
	if handle == 0 {
		return
	}
	font := uiFont
	if size != 18 || bold {
		font = createFont(size, "Segoe UI")
	}
	procSendMessageW.Call(handle, WM_SETFONT, font, 1)
}

func createFont(size int, family string) uintptr {
	weight := uintptr(400)
	if size >= 24 {
		weight = 700
	}
	font, _, _ := procCreateFontW.Call(
		uintptr(-size), 0, 0, 0, weight,
		0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(utf16Ptr(family))),
	)
	return font
}

func setText(handle uintptr, text string) {
	if handle == 0 {
		return
	}
	procSetWindowTextW.Call(handle, uintptr(unsafe.Pointer(utf16Ptr(text))))
}

func getText(handle uintptr) string {
	if handle == 0 {
		return ""
	}
	length, _, _ := procGetWindowTextLen.Call(handle)
	buffer := make([]uint16, int(length)+1)
	procGetWindowTextW.Call(handle, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer)
}

func sendString(handle uintptr, message uintptr, value string) {
	procSendMessageW.Call(handle, message, 0, uintptr(unsafe.Pointer(utf16Ptr(value))))
}

func utf16Ptr(value string) *uint16 {
	ptr, _ := syscall.UTF16PtrFromString(value)
	return ptr
}

func messageBox(owner uintptr, text, title string, flags uintptr) {
	procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(utf16Ptr(text))), uintptr(unsafe.Pointer(utf16Ptr(title))), flags)
}

func loadAppIcon() uintptr {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	iconPath := filepath.Join(filepath.Dir(exe), "AppIcon.ico")
	icon, _, _ := procLoadImageW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(iconPath))),
		IMAGE_ICON, 0, 0,
		LR_LOADFROMFILE|LR_DEFAULTSIZE,
	)
	return icon
}

func openFolder(folder string) {
	_ = os.MkdirAll(folder, 0o755)
	procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("open"))),
		uintptr(unsafe.Pointer(utf16Ptr(folder))),
		0, 0, SW_SHOWNORMAL,
	)
}

func openFileDialog(owner uintptr, title, filter string) string {
	buffer := make([]uint16, 32768)
	filterUTF16 := append(utf16.Encode([]rune(filter)), 0)
	ofn := openFilename{
		LStructSize: uint32(unsafe.Sizeof(openFilename{})),
		HwndOwner:   owner,
		LpstrFilter: &filterUTF16[0],
		LpstrFile:   &buffer[0],
		NMaxFile:    uint32(len(buffer)),
		LpstrTitle:  utf16Ptr(title),
		Flags:       OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_EXPLORER | OFN_NOCHANGEDIR,
	}
	result, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if result == 0 {
		return ""
	}
	return syscall.UTF16ToString(buffer)
}
