// Package statefile lets several ytwatch windows share the files of the user's
// lists. Each window holds a list in memory, so writing it as it is would remove
// what another window added since. Instead the changes of this window are put
// into what the file has now, while a lock keeps the others out.
package statefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	lockWait = 500 * time.Millisecond
	lockPoll = 5 * time.Millisecond
)

// Lock keeps other windows from changing the file at path until unlock is
// called. The lock is on a file of its own, because the list is replaced by a
// rename. It waits for a short time only: a window that hangs must not hang the
// others, so after that the work goes on without the lock.
func Lock(path string) (unlock func()) {
	none := func() {}
	if path == "" {
		return none
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return none
	}

	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return none
	}

	for end := time.Now().Add(lockWait); ; time.Sleep(lockPoll) {
		if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			break
		}
		if time.Now().After(end) {
			break
		}
	}

	return func() { _ = file.Close() } // closing the file ends the lock
}

// ErrBroken means that a file is there but does not hold a list.
var ErrBroken = errors.New("the file is broken")

// Read decodes the list in the file at path into list, from at most limit
// bytes. A file that is missing is an empty list and not an error.
func Read(path string, limit int64, list any) error {
	if path == "" {
		return nil
	}

	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return err
	}
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(list); err != nil {
		return fmt.Errorf("%w: %v", ErrBroken, err)
	}

	return nil
}

// List tells Merge about the entries of a list.
type List[T any] struct {
	ID    func(T) string
	Equal func(a, b T) bool
	// Combine makes one entry of one that changed here and is in the file too.
	// Without it the one of this window is used.
	Combine func(base, mine, disk T) T
}

// Merge puts the changes between base and mine into disk: base is the list as
// this window last read or wrote it, mine is the list now, and disk is what the
// file has. Entries that are new here go first, as the lists have the newest
// first. An entry that another window removed stays removed.
func (l List[T]) Merge(base, mine, disk []T) []T {
	before, now, saved := l.byID(base), l.byID(mine), l.byID(disk)

	var merged []T
	for _, entry := range mine {
		_, known := before[l.ID(entry)]
		_, there := saved[l.ID(entry)]
		if !known && !there {
			merged = append(merged, entry)
		}
	}

	for _, entry := range disk {
		old, known := before[l.ID(entry)]
		current, kept := now[l.ID(entry)]

		switch {
		case known && !kept:
			continue // removed here
		case !kept || known && l.Equal(old, current):
			merged = append(merged, entry)
		case known && l.Combine != nil:
			merged = append(merged, l.Combine(old, current, entry))
		default:
			merged = append(merged, current)
		}
	}

	return merged
}

func (l List[T]) byID(entries []T) map[string]T {
	index := make(map[string]T, len(entries))
	for _, entry := range entries {
		index[l.ID(entry)] = entry
	}

	return index
}
