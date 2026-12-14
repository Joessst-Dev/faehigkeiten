package skillslock

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// The skills CLI holds its mutex for one read and one write only, so a mutex
// older than staleLock was left by a crashed process.
const staleLock = 5 * time.Second

// AcquireTimeout is how long Update waits for the mutex held by another
// process, as the skills CLI does. Tests shorten it.
var AcquireTimeout = 10 * time.Second

// withFileLock runs locked while holding the exclusive companion file
// <lockfilePath>.lock, the mutex the skills CLI uses for its lockfiles.
func withFileLock(lockfilePath string, locked func() error) error {
	absolute, err := filepath.Abs(lockfilePath)
	if err != nil {
		return err
	}
	mutex := absolute + ".lock"
	deadline := time.Now().Add(AcquireTimeout)
	for {
		mutexFile, err := os.OpenFile(mutex, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			mutexFile.Close()
			break
		}
		// On Windows, creating the mutex while its previous holder deletes
		// it fails with a permission error instead.
		if !errors.Is(err, fs.ErrExist) && (runtime.GOOS != "windows" || !errors.Is(err, fs.ErrPermission)) {
			return err
		}
		if fileInfo, err := os.Stat(mutex); err == nil && time.Since(fileInfo.ModTime()) > staleLock {
			breakStale(mutex, fileInfo)
			continue
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is locked by another process; try again", mutex)
		}
		time.Sleep(time.Duration(10+rand.IntN(15)) * time.Millisecond)
	}
	defer os.Remove(mutex)
	return locked()
}

// breakStale removes a stale mutex without removing a live one: only one
// waiter can move it away, and a mutex that another holder took in between
// is put back.
func breakStale(mutex string, stale fs.FileInfo) {
	claimed := fmt.Sprintf("%s.%d.%d.stale", mutex, os.Getpid(), rand.Int64())
	if err := os.Rename(mutex, claimed); err != nil {
		return
	}
	if fileInfo, err := os.Stat(claimed); err == nil && !fileInfo.ModTime().Equal(stale.ModTime()) {
		_ = os.Link(claimed, mutex)
	}
	os.Remove(claimed)
}

// rename replaces newPath, retrying briefly on Windows, where scanners and
// readers can hold the file for a moment.
func rename(oldPath, newPath string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 5
	}
	var err error
	for i := 1; i <= attempts; i++ {
		if err = os.Rename(oldPath, newPath); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i*15) * time.Millisecond)
	}
	return err
}
