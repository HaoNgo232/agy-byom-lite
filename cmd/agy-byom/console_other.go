//go:build !windows

package main

import "syscall"

const (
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

func attachParentConsoleIfNeeded() {}

func messageBox(_, _ string, _ uint32) int32 { return idNo }

func acquireSingleInstanceMutex(_ string) (syscall.Handle, bool) { return 0, false }

func releaseMutex(_ syscall.Handle) {}

func spawnDetached(_ string, _ ...string) error { return nil }
