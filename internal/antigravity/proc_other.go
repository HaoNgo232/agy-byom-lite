//go:build !windows

package antigravity

import (
	"errors"
	"time"

	"agy-byom/internal/config"
)

func GetAntigravityRuntimeStatus(gatewayStartedAt time.Time, envActive bool) AntigravityRuntimeStatus {
	return computeAntigravityRuntimeStatus(FindAntigravityExe(), 0, nil, gatewayStartedAt, envActive)
}

func LaunchAntigravity(config.Config) error {
	return errors.New("LaunchAntigravity is supported only on Windows")
}

func RestartAntigravity(config.Config) error {
	return errors.New("RestartAntigravity is supported only on Windows")
}
