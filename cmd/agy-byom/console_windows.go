//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	procGetFileType   = kernel32.NewProc("GetFileType")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procCreateMutexW  = kernel32.NewProc("CreateMutexW")
	procMessageBoxW   = user32.NewProc("MessageBoxW")
)

const (
	fileTypeUnknown = 0
	fileTypeDisk    = 1
	fileTypeChar    = 2
	fileTypePipe    = 3

	attachParentProcess = ^uint32(0) // ATTACH_PARENT_PROCESS (-1)
	errorAlreadyExists  = 183

	createNoWindow  = 0x08000000
	detachedProcess = 0x00000008

	mbOK           = 0x00000000
	mbYesNoCancel  = 0x00000003
	mbYesNo        = 0x00000004
	mbIconError    = 0x00000010
	mbIconQuestion = 0x00000020
	mbIconWarning  = 0x00000030
	mbIconInfo     = 0x00000040

	idCancel = 2
	idYes    = 6
	idNo     = 7
)

func stdHandleAttached(stdHandle int) bool {
	h, err := syscall.GetStdHandle(stdHandle)
	if err != nil || h == 0 || h == syscall.InvalidHandle {
		return false
	}
	ft, _, _ := procGetFileType.Call(uintptr(h))
	return ft == fileTypePipe || ft == fileTypeDisk || ft == fileTypeChar
}

// attachParentConsoleIfNeeded attaches to the parent process's console only
// when stdout is unattached (e.g., running an interactive CLI subcommand from
// a -H windowsgui binary). Pipes and redirected files are left untouched.
func attachParentConsoleIfNeeded() {
	outAttached := stdHandleAttached(syscall.STD_OUTPUT_HANDLE)
	if outAttached {
		return
	}
	errAttached := stdHandleAttached(syscall.STD_ERROR_HANDLE)
	r, _, _ := procAttachConsole.Call(uintptr(attachParentProcess))
	if r == 0 {
		return
	}
	if conOut, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = conOut
	}
	if !errAttached {
		if conErr, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stderr = conErr
		}
	}
}

func messageBox(title, text string, flags uint32) int32 {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(m)),
		uintptr(unsafe.Pointer(t)),
		uintptr(flags),
	)
	return int32(r)
}

func acquireSingleInstanceMutex(name string) (syscall.Handle, bool) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return 0, false
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		_ = syscall.CloseHandle(syscall.Handle(h))
		return 0, true
	}
	return syscall.Handle(h), false
}

func releaseMutex(handle syscall.Handle) {
	if handle != 0 && handle != syscall.InvalidHandle {
		_ = syscall.CloseHandle(handle)
	}
}

func spawnDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags:    createNoWindow | detachedProcess,
		HideWindow:       true,
		NoInheritHandles: true,
	}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}
