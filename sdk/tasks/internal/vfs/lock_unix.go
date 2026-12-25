// Copyright 2026 Hans Kohlreiter
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package vfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Lock acquires an exclusive advisory flock on path, creating the file if
// necessary. It blocks until the lock is available. The returned unlock
// function releases the lock and closes the file descriptor.
// This is the unix implementation; see lock_other.go for the fail-closed stub.
func (osFS) Lock(path string) (func() error, error) {
	return blocking(flock(path, syscall.LOCK_EX))
}

// blocking is flock's result for a blocking lock, which must hold the lock or
// fail: a not-ok without an error would hand the caller no unlock and no
// error, and it would write as if it held the lock.
func blocking(unlock func() error, ok bool, err error) (func() error, error) {
	if err == nil && !ok {
		return nil, errors.New("vfs.Lock flock: a blocking lock returned without the lock")
	}
	return unlock, err
}

// TryLock is Lock with LOCK_NB: a lock another open file holds is ok false.
func (osFS) TryLock(path string) (func() error, bool, error) {
	return flock(path, syscall.LOCK_EX|syscall.LOCK_NB)
}

// LockDir locks dir and then name in it (see FS.LockDir).
func (osFS) LockDir(dir, name string) (func() error, error) {
	return blocking(flockDir(dir, name, syscall.LOCK_EX))
}

// TryLockDir is LockDir with LOCK_NB.
func (osFS) TryLockDir(dir, name string) (func() error, bool, error) {
	return flockDir(dir, name, syscall.LOCK_EX|syscall.LOCK_NB)
}

func flockDir(dir, name string, how int) (unlock func() error, ok bool, err error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, false, fmt.Errorf("vfs.LockDir open: %w", err)
	}
	unlockDir, ok, err := flockFile(d, how)
	if cannotLockDir(err) {
		// The descriptor stays open, so that the check below still knows the
		// directory.
		if d, err = os.Open(dir); err != nil {
			return nil, false, fmt.Errorf("vfs.LockDir open: %w", err)
		}
		unlockDir, ok, err = d.Close, true, nil
	}
	if err != nil || !ok {
		return nil, false, err
	}
	unlockFile, ok, err := flock(filepath.Join(dir, name), how)
	if err != nil && !stillAt(d, dir) {
		err = ErrDirMoved
	}
	if err != nil || !ok {
		return nil, false, errors.Join(err, unlockDir())
	}
	unlock = func() error { return errors.Join(unlockFile(), unlockDir()) }
	if !stillAt(d, dir) {
		return nil, false, errors.Join(ErrDirMoved, unlock())
	}
	return unlock, true, nil
}

// cannotLockDir reports whether err is a filesystem that does not lock a
// directory: NFS needs a descriptor open for writing, which a directory never
// has.
func cannotLockDir(err error) bool {
	return errors.Is(err, syscall.EBADF) || errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENOLCK) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP)
}

// stillAt reports whether path still names the open directory d.
func stillAt(d *os.File, path string) bool {
	held, err := d.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && os.SameFile(held, now)
}

func flock(path string, how int) (unlock func() error, ok bool, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, fmt.Errorf("vfs.Lock open: %w", err)
	}
	return flockFile(f, how)
}

// flockFile locks the open file f, and closes it when it does not get the lock
// or when the lock is released.
func flockFile(f *os.File, how int) (unlock func() error, ok bool, err error) {
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("vfs.Lock flock: %w", err)
	}
	unlock = func() error {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
			_ = f.Close()
			return fmt.Errorf("vfs.Lock unlock: %w", err)
		}
		return f.Close()
	}
	return unlock, true, nil
}
