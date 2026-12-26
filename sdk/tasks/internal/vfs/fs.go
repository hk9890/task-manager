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

// Package vfs is the disk seam: the only package in sdk/tasks that is
// permitted to import os or syscall. All file operations go through the FS
// interface so that tests can substitute an in-memory implementation without
// touching the real filesystem.
package vfs

import (
	"context"
	"errors"
	"os"
	"syscall"
)

// FS is the single gateway to all filesystem operations used by the store.
// Every method mirrors a standard os/syscall operation; callers use the seam
// instead of calling os directly so the implementation can be swapped for
// tests or fault injection.
type FS interface {
	// ReadDir reads the directory named by dir and returns a list of entries.
	ReadDir(dir string) ([]os.DirEntry, error)

	// ReadFile reads the named file and returns its contents.
	ReadFile(name string) ([]byte, error)

	// Stat returns the FileInfo for the named file.
	Stat(name string) (os.FileInfo, error)

	// WriteAtomic writes data to name atomically: write to a temp file in the
	// same directory, fsync, then rename over name. On a crash the target is
	// either fully written or untouched — never torn. A file that exists keeps
	// its permissions; perm is for a new one.
	WriteAtomic(name string, data []byte, perm os.FileMode) error

	// Append opens name (creating it if necessary) with O_APPEND and writes
	// data, then fsyncs. When the file does not end in a line feed, one is
	// written first, so data always starts a line. A write that fails leaves the
	// file as it was. Used for the immutable comment sidecar.
	Append(name string, data []byte, perm os.FileMode) error

	// WriteInPlace replaces the content of name, creating it if necessary, by
	// truncating and writing the file itself: no temp file and no rename, so a
	// lock held on the file stays held, and no fsync. It is for a lock file's
	// informative content, which a reader may find empty or half written.
	WriteInPlace(name string, data []byte, perm os.FileMode) error

	// Rename atomically renames (moves) oldpath to newpath.
	Rename(oldpath, newpath string) error

	// MoveTree atomically renames the directory tree at src to dst. dst must not
	// exist and its parent must. When src and dst are on different filesystems
	// it moves nothing and returns an error that is ErrCrossDevice; the caller
	// then combines CopyTree with a rename of its own on each side.
	MoveTree(src, dst string) error

	// CopyTree copies the directory tree at src to dst, durably. dst must not
	// exist and its parent must. Only directories and regular files are copied;
	// any other file type is an error rather than a silent omission, and
	// permissions are reproduced exactly. src is never changed. A copy that
	// fails leaves what it wrote at dst.
	CopyTree(src, dst string) error

	// MkdirAll creates dir and any necessary parents with the given perm.
	MkdirAll(dir string, perm os.FileMode) error

	// Remove removes the named file or empty directory.
	Remove(name string) error

	// RemoveAll removes path and any children it contains. A path that does not
	// exist is not an error (matching os.RemoveAll).
	RemoveAll(path string) error

	// Lock acquires an exclusive advisory lock on the file at path (creating it
	// if necessary). It returns an unlock function that must be called to
	// release the lock. The lock is process-wide advisory (flock on unix).
	//
	// Platform contract: Lock is implemented only for unix targets (Linux, macOS,
	// etc.). On non-unix targets it returns an error immediately (fails closed)
	// rather than silently providing no mutual exclusion. Production builds must
	// target a unix OS.
	Lock(path string) (unlock func() error, err error)

	// TryLock is Lock without the wait: when another holder has the lock it
	// returns ok false and holds nothing, so a caller that needs several locks
	// can release what it holds instead of waiting while it holds it. The
	// platform contract is Lock's.
	TryLock(path string) (unlock func() error, ok bool, err error)

	// LockDir is Lock for the directory dir and the file name inside it, both
	// held as one lock. The lock on the directory survives the deletion of the
	// file, which a clean-up of untracked files does, and moves with the
	// directory. The lock on the file keeps out a holder that knows only the
	// file; it is also the whole lock where the filesystem cannot lock a
	// directory. When dir was moved or removed during the wait, LockDir holds
	// nothing and returns ErrDirMoved.
	LockDir(dir, name string) (unlock func() error, err error)

	// TryLockDir is LockDir without the wait, on TryLock's terms.
	TryLockDir(dir, name string) (unlock func() error, ok bool, err error)

	// Getwd returns the current working directory.
	Getwd() (string, error)

	// EvalSymlinks returns path with any symbolic links resolved. It requires
	// the path to exist; a non-existent path returns an error so the caller can
	// fall back to the lexical (cleaned) path. Used by store resolution to
	// compare canonical project paths (CONFIG-SPEC §4).
	EvalSymlinks(path string) (string, error)

	// Watch sends the path of each entry that is created, written, renamed or
	// removed directly inside dir, or directly inside one of its subdirectories
	// named in subdirs. A named subdirectory that does not exist yet is watched
	// from the moment it appears. An empty path reports that changes were lost
	// and nothing is known about them.
	//
	// The receiver must keep receiving. The channel closes when ctx is done,
	// when dir itself is removed or renamed, or when a named subdirectory
	// appears and cannot be watched.
	Watch(ctx context.Context, dir string, subdirs []string) (<-chan string, error)
}

// ErrCrossDevice is a MoveTree between two filesystems, which no rename can do.
var ErrCrossDevice = errors.New("source and destination are on different filesystems")

// ErrDirMoved is a LockDir whose directory left its path during the wait.
var ErrDirMoved = errors.New("directory was moved")

// IsNotExist reports whether err represents a "file not found" condition,
// matching os.ErrNotExist. Callers use this instead of os.IsNotExist so that
// the os import stays inside this package.
func IsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// IsNotDir reports whether err is a path that leads through a file, which
// IsNotExist does not cover.
func IsNotDir(err error) bool {
	return errors.Is(err, syscall.ENOTDIR)
}
