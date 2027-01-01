//go:build !windows

package version

import (
	"errors"
	"fmt"
	"os"
)

func swapBinary(tmpPath, targetPath string) error {
	oldPath := targetPath + ".old"

	if _, err := os.Stat(targetPath); errors.Is(err, os.ErrNotExist) {
		if renameErr := os.Rename(tmpPath, targetPath); renameErr != nil {
			return fmt.Errorf("install update %s: %w", targetPath, renameErr)
		}
		return nil
	} else if err != nil {
		return fmt.Errorf("stat target executable: %w", err)
	}

	_ = os.Remove(oldPath)
	if err := os.Rename(targetPath, oldPath); err != nil {
		return fmt.Errorf("move current binary aside (%s -> %s): %w", targetPath, oldPath, err)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		if rbErr := os.Rename(oldPath, targetPath); rbErr != nil {
			return fmt.Errorf("install update failed (%w) and rollback failed (%v)", err, rbErr)
		}
		return fmt.Errorf("install update failed (rolled back): %w", err)
	}

	return nil
}
