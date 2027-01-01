//go:build windows

package version

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const (
	winErrAccessDenied     = syscall.Errno(5)
	winErrSharingViolation = syscall.Errno(32)
)

// swapBinary moves targetPath -> targetPath+".old" (if it exists) and then
// renames tmpPath -> targetPath, restoring the backup if the final rename fails.
// Bounded retries handle transient Windows AV/scanner or exiting-process locks.
func swapBinary(tmpPath, targetPath string) error {
	oldPath := targetPath + ".old"

	if _, err := os.Stat(targetPath); errors.Is(err, os.ErrNotExist) {
		if renameErr := renameWithRetry(tmpPath, targetPath, 6, 30*time.Millisecond); renameErr != nil {
			return fmt.Errorf("install update %s: %w", targetPath, renameErr)
		}
		return nil
	} else if err != nil {
		return fmt.Errorf("stat target executable: %w", err)
	}

	_ = os.Remove(oldPath)
	backupPath := oldPath
	if _, statErr := os.Stat(oldPath); statErr == nil {
		backupPath = fmt.Sprintf("%s.old.%d", targetPath, time.Now().UnixNano())
	}

	if err := renameWithRetry(targetPath, backupPath, 6, 30*time.Millisecond); err != nil {
		return fmt.Errorf("move current binary aside (%s -> %s): %w", targetPath, backupPath, err)
	}

	if err := renameWithRetry(tmpPath, targetPath, 6, 30*time.Millisecond); err != nil {
		if rbErr := renameWithRetry(backupPath, targetPath, 6, 30*time.Millisecond); rbErr != nil {
			return fmt.Errorf("install update failed (%w) and rollback failed (%v)", err, rbErr)
		}
		return fmt.Errorf("install update failed (rolled back): %w", err)
	}

	return nil
}

func renameWithRetry(src, dst string, maxAttempts int, maxBackoff time.Duration) error {
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isTransientLockErr(err) || attempt == maxAttempts-1 {
			break
		}
		delay := time.Duration(attempt+1) * 10 * time.Millisecond
		if delay > maxBackoff {
			delay = maxBackoff
		}
		time.Sleep(delay)
	}
	return lastErr
}

func isTransientLockErr(err error) bool {
	return errors.Is(err, winErrAccessDenied) ||
		errors.Is(err, winErrSharingViolation) ||
		errors.Is(err, os.ErrPermission)
}
