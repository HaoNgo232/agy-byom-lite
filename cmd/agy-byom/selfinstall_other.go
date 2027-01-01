//go:build !windows

package main

import "fmt"

func runDoubleClickEntry() error {
	printUsage()
	return nil
}

func runSelfInstall(_, _, _ bool) error {
	return fmt.Errorf("self-install is only supported on Windows")
}

func cmdUninstallGUI() error {
	return fmt.Errorf("GUI uninstall is only supported on Windows")
}

func scheduleRestartAfterUpdate(_ string) {}
