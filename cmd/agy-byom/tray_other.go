//go:build !windows

package main

import "agy-byom/internal/config"

func startTray(_ string, _ func() config.Config, _ func()) func() {
	return func() {}
}

func openURL(_ string) {}
