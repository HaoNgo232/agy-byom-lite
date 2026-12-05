//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

//go:embed tray.ico
var trayIconBytes []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procPostMessageW       = user32.NewProc("PostMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procLoadIconW          = user32.NewProc("LoadIconW")
	procLoadImageW         = user32.NewProc("LoadImageW")
	procDestroyIcon        = user32.NewProc("DestroyIcon")
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenuW        = user32.NewProc("AppendMenuW")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procShellNotifyIconW   = shell32.NewProc("Shell_NotifyIconW")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	nimAdd    = 0x00000000
	nimDelete = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmBottomAlign = 0x0020
	tpmRightAlign  = 0x0008
	tpmNonotify    = 0x0080
	tpmReturnCmd   = 0x0100

	idiApplication = 32512
	imageIcon      = 1
	lrLoadFromFile = 0x0010
	lrDefaultSize  = 0x0040

	menuOpenStudio = 1001
	menuLaunchAgy  = 1002
	menuQuit       = 1003
)

type point struct {
	X, Y int32
}

type msg struct {
	Hwnd    syscall.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     syscall.Handle
	HIcon         syscall.Handle
	HCursor       syscall.Handle
	HbrBackground syscall.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       syscall.Handle
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             syscall.Handle
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            syscall.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     syscall.Handle
}

func startTray(addr string, onQuit func()) func() {
	ready := make(chan syscall.Handle, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		className, _ := syscall.UTF16PtrFromString("AgyByomLiteTrayClass")
		windowTitle, _ := syscall.UTF16PtrFromString("BYOM Lite")
		studioURL := fmt.Sprintf("http://%s/studio", addr)

		var hwnd syscall.Handle

		wndProc := syscall.NewCallback(func(h syscall.Handle, message uint32, wParam, lParam uintptr) uintptr {
			switch message {
			case wmTrayIcon:
				if lParam == wmRButtonUp || lParam == wmContextMenu || lParam == wmLButtonUp {
					showTrayMenu(h, studioURL, onQuit)
				}
				return 0
			case wmCommand:
				switch loword(wParam) {
				case menuOpenStudio:
					openURL(studioURL)
				case menuLaunchAgy:
					launchAntigravity()
				case menuQuit:
					if onQuit != nil {
						onQuit()
					}
					procDestroyWindow.Call(uintptr(h))
				}
				return 0
			case wmClose:
				procDestroyWindow.Call(uintptr(h))
				return 0
			case wmDestroy:
				removeTrayIcon(h)
				procPostQuitMessage.Call(0)
				return 0
			}
			ret, _, _ := procDefWindowProcW.Call(uintptr(h), uintptr(message), wParam, lParam)
			return ret
		})

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   wndProc,
			HInstance:     syscall.Handle(hInst),
			LpszClassName: className,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		h, _, _ := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(windowTitle)),
			0,
			0, 0, 0, 0,
			0, 0, hInst, 0,
		)
		hwnd = syscall.Handle(h)
		if hwnd == 0 {
			ready <- 0
			return
		}

		hIcon := loadTrayIcon()
		var nid notifyIconDataW
		nid.CbSize = uint32(unsafe.Sizeof(nid))
		nid.Hwnd = hwnd
		nid.UID = 1
		nid.UFlags = nifMessage | nifIcon | nifTip
		nid.UCallbackMessage = wmTrayIcon
		nid.HIcon = hIcon
		tip, _ := syscall.UTF16FromString(fmt.Sprintf("BYOM Lite (%s)", addr))
		copy(nid.SzTip[:], tip)
		procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

		ready <- hwnd

		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()

	hwnd := <-ready
	return func() {
		if hwnd != 0 {
			procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
		}
	}
}

func showTrayMenu(hwnd syscall.Handle, studioURL string, onQuit func()) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	sOpen, _ := syscall.UTF16PtrFromString("Open BYOM Studio")
	sLaunch, _ := syscall.UTF16PtrFromString("Launch Antigravity")
	sQuit, _ := syscall.UTF16PtrFromString("Quit")

	procAppendMenuW.Call(hMenu, mfString, menuOpenStudio, uintptr(unsafe.Pointer(sOpen)))
	procAppendMenuW.Call(hMenu, mfString, menuLaunchAgy, uintptr(unsafe.Pointer(sLaunch)))
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(hMenu, mfString, menuQuit, uintptr(unsafe.Pointer(sQuit)))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(uintptr(hwnd))

	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightAlign|tpmBottomAlign|tpmReturnCmd|tpmNonotify,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		uintptr(hwnd),
		0,
	)
	switch cmd {
	case menuOpenStudio:
		openURL(studioURL)
	case menuLaunchAgy:
		launchAntigravity()
	case menuQuit:
		if onQuit != nil {
			onQuit()
		}
		procDestroyWindow.Call(uintptr(hwnd))
	}
}

func removeTrayIcon(hwnd syscall.Handle) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func loadTrayIcon() syscall.Handle {
	if len(trayIconBytes) > 0 {
		icoPath := filepath.Join(os.TempDir(), "agy-byom-lite-tray.ico")
		if err := os.WriteFile(icoPath, trayIconBytes, 0o600); err == nil {
			p, _ := syscall.UTF16PtrFromString(icoPath)
			h, _, _ := procLoadImageW.Call(
				0,
				uintptr(unsafe.Pointer(p)),
				imageIcon,
				0, 0,
				lrLoadFromFile|lrDefaultSize,
			)
			if h != 0 {
				return syscall.Handle(h)
			}
		}
	}
	hIcon, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return syscall.Handle(hIcon)
}

func loword(v uintptr) uint16 {
	return uint16(v & 0xffff)
}

func openURL(u string) {
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

func launchAntigravity() {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return
	}
	cmdPath := filepath.Join(appData, "agy-byom", "launch-antigravity.cmd")
	if _, err := os.Stat(cmdPath); err == nil {
		_ = exec.Command("cmd", "/c", cmdPath).Start()
	}
}
