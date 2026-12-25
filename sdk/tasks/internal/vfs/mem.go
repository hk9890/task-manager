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

package vfs

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// fault is a single registered error injection: when the named op is called
// with a path matching pathGlob, it returns err instead of executing.
// A fault is consumed on first match (fires exactly once).
type fault struct {
	op       string
	pathGlob string
	err      error
}

// memFileInfo implements os.FileInfo for in-memory files and directories.
type memFileInfo struct {
	name  string
	size  int64
	isDir bool
}

func (fi *memFileInfo) Name() string       { return filepath.Base(fi.name) }
func (fi *memFileInfo) Size() int64        { return fi.size }
func (fi *memFileInfo) Mode() os.FileMode  { return 0o644 }
func (fi *memFileInfo) ModTime() time.Time { return time.Time{} }
func (fi *memFileInfo) IsDir() bool        { return fi.isDir }
func (fi *memFileInfo) Sys() any           { return nil }

// memDirEntry implements os.DirEntry for ReadDir results. It holds (does not
// embed) a memFileInfo so it does not accidentally promote memFileInfo's
// os.FileInfo methods.
type memDirEntry struct{ fi memFileInfo }

func (e *memDirEntry) Name() string               { return e.fi.Name() }
func (e *memDirEntry) IsDir() bool                { return e.fi.IsDir() }
func (e *memDirEntry) Type() os.FileMode          { return 0 }
func (e *memDirEntry) Info() (os.FileInfo, error) { return &e.fi, nil }

// Mem is an in-memory implementation of FS. It is safe for concurrent use.
//
// WriteAtomic and Append are plain map writes (fsync is a no-op), so Mem
// cannot model a crash before the parent-directory fsync or a torn append:
// durability is proven on a real disk at L3. Lock is an in-process mutex — it
// does not prove cross-process flock behaviour; cmd/lock_cli_test.go does, from
// separate processes. ReadDir sees all prior writes within the same Mem.
//
// A write, rename, move or lock whose parent directory is missing fails with
// an os.ErrNotExist-wrapped error, as osFS does.
//
// Use FailOn to inject errors: the first fault whose op+pathGlob matches a
// call returns the registered error and is consumed (fires exactly once). Call
// FailOn multiple times to inject multiple failures on the same call site.
type Mem struct {
	mu    sync.Mutex
	files map[string][]byte // full path → content
	dirs  map[string]bool   // full paths of known directories

	// faults is a FIFO queue of registered faults. The first matching entry
	// for a given (op, path) pair is consumed and returned.
	faults []fault

	// locks maps lock paths to their in-process mutex. Access is guarded by mu.
	locks map[string]*sync.Mutex

	// watches holds every Watch whose context is not done. Access is guarded
	// by mu.
	watches map[*memWatch]struct{}
}

// memWatch is one Watch call. Its paths wait in pending, so a mutation never
// blocks on a receiver while it holds Mem.mu.
type memWatch struct {
	dirs    map[string]bool
	pending []string      // guarded by Mem.mu
	wake    chan struct{} // capacity 1: pending is not empty
}

// NewMem returns a new empty in-memory FS.
func NewMem() *Mem {
	return &Mem{
		files: make(map[string][]byte),
		dirs:  make(map[string]bool),
		locks: make(map[string]*sync.Mutex),

		watches: make(map[*memWatch]struct{}),
	}
}

// FailOn registers a fault: the next call to op whose path matches pathGlob
// will return err instead of executing. The fault is consumed after it fires.
// pathGlob follows filepath.Match semantics. Multiple calls to FailOn stack
// (FIFO): each registers one additional failure.
func (m *Mem) FailOn(op, pathGlob string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.faults = append(m.faults, fault{op: op, pathGlob: pathGlob, err: err})
}

// checkFault looks for a matching fault for (op, path), consumes it if found,
// and returns its error. Returns nil if no fault matches. Must be called with
// m.mu held.
func (m *Mem) checkFault(op, path string) error {
	for i, f := range m.faults {
		if f.op != op {
			continue
		}
		matched, err := filepath.Match(f.pathGlob, path)
		if err != nil {
			continue
		}
		if matched {
			m.faults = append(m.faults[:i], m.faults[i+1:]...)
			return f.err
		}
	}
	return nil
}

// ensureDir records the directory path and all its ancestors as known
// directories. Must be called with m.mu held.
func (m *Mem) ensureDir(dir string) {
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		if m.dirs[d] {
			break
		}
		m.dirs[d] = true
	}
	m.dirs["/"] = true
}

// requireParentDir returns an os.ErrNotExist-wrapped error when the parent
// directory of name does not exist. what labels the directory in the message
// (e.g. "parent directory" or "destination parent directory"). Must be called
// with m.mu held.
func (m *Mem) requireParentDir(name, what string) error {
	parent := filepath.Dir(name)
	if !m.dirs[parent] {
		return fmt.Errorf("%w: %s does not exist: %s", os.ErrNotExist, what, parent)
	}
	return nil
}

// ReadDir reads the named directory and returns a sorted list of entries
// (files and immediate subdirectories) whose parent is exactly dir.
func (m *Mem) ReadDir(dir string) ([]os.DirEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("ReadDir", dir); err != nil {
		return nil, err
	}

	dir = filepath.Clean(dir)

	seen := make(map[string]bool)
	var entries []os.DirEntry

	for path, data := range m.files {
		if filepath.Dir(path) == dir {
			name := filepath.Base(path)
			if !seen[name] {
				seen[name] = true
				entries = append(entries, &memDirEntry{fi: memFileInfo{name: name, size: int64(len(data)), isDir: false}})
			}
		}
	}

	for d := range m.dirs {
		if d == dir {
			continue
		}
		if filepath.Dir(d) == dir {
			name := filepath.Base(d)
			if !seen[name] {
				seen[name] = true
				entries = append(entries, &memDirEntry{fi: memFileInfo{name: name, isDir: true}})
			}
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	return entries, nil
}

// ReadFile reads and returns the contents of the named file.
func (m *Mem) ReadFile(name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("ReadFile", name); err != nil {
		return nil, err
	}

	data, ok := m.files[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", os.ErrNotExist, name)
	}
	return bytes.Clone(data), nil
}

// Stat returns FileInfo for the named file or directory.
func (m *Mem) Stat(name string) (os.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("Stat", name); err != nil {
		return nil, err
	}

	if data, ok := m.files[name]; ok {
		return &memFileInfo{name: name, size: int64(len(data))}, nil
	}
	if m.dirs[name] {
		return &memFileInfo{name: name, isDir: true}, nil
	}
	return nil, fmt.Errorf("%w: %s", os.ErrNotExist, name)
}

// WriteAtomic writes data to name, replacing any previous content. On Mem the
// write is atomic by definition — there is no torn intermediate state.
//
// The parent directory must already exist (created via MkdirAll); if it does
// not, WriteAtomic returns an os.ErrNotExist-wrapped error, matching the
// behaviour of the real osFS which calls os.CreateTemp and fails with ENOENT
// when the parent directory is absent.
func (m *Mem) WriteAtomic(name string, data []byte, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("WriteAtomic", name); err != nil {
		return err
	}

	if err := m.requireParentDir(name, "parent directory"); err != nil {
		return err
	}

	m.files[name] = bytes.Clone(data)
	m.changed(name)
	return nil
}

// WriteInPlace sets the content of name, as WriteAtomic does: the Mem has no
// file identity a rename could replace, so a lock on name is unaffected either
// way. It honours FailOn("WriteInPlace", …).
func (m *Mem) WriteInPlace(name string, data []byte, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("WriteInPlace", name); err != nil {
		return err
	}
	if err := m.requireParentDir(name, "parent directory"); err != nil {
		return err
	}
	m.files[name] = bytes.Clone(data)
	m.changed(name)
	return nil
}

// Append appends data to the named file, creating it if it does not exist.
//
// The parent directory must already exist (created via MkdirAll); if it does
// not, Append returns an os.ErrNotExist-wrapped error, matching the behaviour
// of the real osFS which calls os.OpenFile with O_APPEND and fails with ENOENT
// when the parent directory is absent.
func (m *Mem) Append(name string, data []byte, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("Append", name); err != nil {
		return err
	}

	if err := m.requireParentDir(name, "parent directory"); err != nil {
		return err
	}

	existing := m.files[name]
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		data = append([]byte("\n"), data...)
	}
	combined := make([]byte, len(existing)+len(data))
	copy(combined, existing)
	copy(combined[len(existing):], data)
	m.files[name] = combined
	m.changed(name)
	return nil
}

// Rename moves oldpath to newpath. If a fault is registered for "Rename" and
// the oldpath matches, the error is returned and no files are modified.
//
// Mem.Rename supports files only. Renaming a directory is not implemented
// (it would silently leave child-path keys orphaned); move a directory with
// MoveTree. Production code renames only single files: an issue .md between
// partitions, and a staged content sidecar.
//
// The destination parent directory must already exist; if it does not, Rename
// returns an os.ErrNotExist-wrapped error, matching real osFS behaviour.
func (m *Mem) Rename(oldpath, newpath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("Rename", oldpath); err != nil {
		return err
	}

	if m.dirs[oldpath] {
		return fmt.Errorf("vfs.Mem.Rename: renaming directories is not supported: %s", oldpath)
	}

	data, ok := m.files[oldpath]
	if !ok {
		return fmt.Errorf("%w: %s", os.ErrNotExist, oldpath)
	}

	if err := m.requireParentDir(newpath, "destination parent directory"); err != nil {
		return err
	}

	m.files[newpath] = bytes.Clone(data)
	delete(m.files, oldpath)
	m.changed(oldpath)
	m.changed(newpath)
	return nil
}

// MoveTree moves the directory tree at src to dst by re-keying every file and
// directory path under src. Mem has one flat namespace, so no move is across
// filesystems unless a test injects ErrCrossDevice. src must be a known
// directory and dst must not exist.
func (m *Mem) MoveTree(src, dst string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.copyTree("MoveTree", src, dst); err != nil {
		return err
	}
	src = filepath.Clean(src)
	maps.DeleteFunc(m.files, func(p string, _ []byte) bool { return within(src, p) })
	maps.DeleteFunc(m.dirs, func(d string, _ bool) bool { return within(src, d) })
	m.changed(src)
	return nil
}

// CopyTree copies every file and directory path under src to dst.
func (m *Mem) CopyTree(src, dst string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.copyTree("CopyTree", src, dst)
}

// copyTree is CopyTree for a caller that holds m.mu; op names the operation to
// fault injection and in errors.
func (m *Mem) copyTree(op, src, dst string) error {
	if err := m.checkFault(op, src); err != nil {
		return err
	}
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	if !m.dirs[src] {
		return fmt.Errorf("%w: %s", os.ErrNotExist, src)
	}
	if _, isFile := m.files[dst]; isFile || m.dirs[dst] {
		return fmt.Errorf("vfs.Mem.%s: destination already exists: %s", op, dst)
	}
	if err := m.requireParentDir(dst, "destination parent directory"); err != nil {
		return err
	}
	// Collect before mutating: adding to the maps while ranging over them would
	// make the visit order decide the result.
	files, dirs := maps.Clone(m.files), maps.Clone(m.dirs)
	for p, data := range files {
		if within(src, p) {
			m.files[dst+strings.TrimPrefix(p, src)] = bytes.Clone(data)
		}
	}
	for d := range dirs {
		if within(src, d) {
			m.dirs[dst+strings.TrimPrefix(d, src)] = true
		}
	}
	m.ensureDir(dst)
	m.changed(dst)
	return nil
}

// within reports whether path is dir or lies under it.
func within(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// MkdirAll records dir and all its ancestors as known directories. On Mem this
// is a no-op for purposes of file access (files can be written anywhere), but
// it makes the directory visible in ReadDir.
func (m *Mem) MkdirAll(dir string, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("MkdirAll", dir); err != nil {
		return err
	}

	dir = filepath.Clean(dir)
	if !m.dirs[dir] {
		m.ensureDir(dir)
		m.changed(dir)
	}
	return nil
}

// Remove removes the named file.
func (m *Mem) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("Remove", name); err != nil {
		return err
	}

	if _, ok := m.files[name]; !ok {
		if m.dirs[name] {
			delete(m.dirs, name)
			m.changed(name)
			return nil
		}
		return fmt.Errorf("%w: %s", os.ErrNotExist, name)
	}
	delete(m.files, name)
	m.changed(name)
	return nil
}

// RemoveAll removes path and everything under it. Mem has one flat namespace, so
// "under" is a path-prefix match. A path that does not exist is not an error.
func (m *Mem) RemoveAll(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("RemoveAll", path); err != nil {
		return err
	}

	path = filepath.Clean(path)
	prefix := path + string(filepath.Separator)
	for p := range m.files {
		if p == path || strings.HasPrefix(p, prefix) {
			delete(m.files, p)
		}
	}
	for d := range m.dirs {
		if d == path || strings.HasPrefix(d, prefix) {
			delete(m.dirs, d)
		}
	}
	m.changed(path)
	return nil
}

// Lock acquires an in-process exclusive lock on path. Multiple sequential
// callers within the same process are serialized. The lock does not interact
// with the real filesystem — see Mem for where cross-process locking is proven.
//
// Like every other method it honours FailOn("Lock", …), so the lock-acquisition
// failure path — reachable in production on a read-only filesystem, on a mount
// without flock support (ENOLCK), or when .tasks is removed under an open
// handle — can be exercised at L2. It also refuses a path whose parent
// directory does not exist, matching osFS.Lock, whose O_CREATE open fails
// ENOENT there: without that check Mem would grant a lock on a store the OS
// implementation cannot lock at all.
func (m *Mem) Lock(path string) (func() error, error) {
	lmu, err := m.lockMutex("Lock", path)
	if err != nil {
		return nil, err
	}
	lmu.Lock()
	return func() error { lmu.Unlock(); return nil }, nil
}

// TryLock is Lock without the wait: a lock already held is ok false. It
// honours FailOn("TryLock", …) and refuses a missing parent directory as Lock
// does.
func (m *Mem) TryLock(path string) (func() error, bool, error) {
	lmu, err := m.lockMutex("TryLock", path)
	if err != nil {
		return nil, false, err
	}
	if !lmu.TryLock() {
		return nil, false, nil
	}
	return func() error { lmu.Unlock(); return nil }, true, nil
}

// LockDir is Lock on the file name in dir. Mem moves no lock with a directory,
// so ErrDirMoved comes from the real filesystem only.
func (m *Mem) LockDir(dir, name string) (func() error, error) {
	return m.Lock(filepath.Join(dir, name))
}

// TryLockDir is TryLock on the file name in dir.
func (m *Mem) TryLockDir(dir, name string) (func() error, bool, error) {
	return m.TryLock(filepath.Join(dir, name))
}

// lockMutex returns the in-process mutex for path, after the fault and
// parent-directory checks op shares with every other method.
func (m *Mem) lockMutex(op, path string) (*sync.Mutex, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkFault(op, path); err != nil {
		return nil, err
	}
	if err := m.requireParentDir(path, "parent directory"); err != nil {
		return nil, fmt.Errorf("vfs.Lock open: %w", err)
	}
	lmu, ok := m.locks[path]
	if !ok {
		lmu = &sync.Mutex{}
		m.locks[path] = lmu
	}
	return lmu, nil
}

// Getwd returns "/" as the working directory for the in-memory filesystem.
func (m *Mem) Getwd() (string, error) {
	return "/", nil
}

// EvalSymlinks returns the cleaned path if it names an existing file or
// directory. Mem has no symbolic links, so resolution is the identity (after
// Clean). A non-existent path returns an os.ErrNotExist-wrapped error, matching
// filepath.EvalSymlinks, so resolution callers fall back to the lexical path.
func (m *Mem) EvalSymlinks(path string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clean := filepath.Clean(path)
	if _, ok := m.files[clean]; ok {
		return clean, nil
	}
	if m.dirs[clean] {
		return clean, nil
	}
	return "", fmt.Errorf("%w: %s", os.ErrNotExist, path)
}

// Watch reports the mutations made through this Mem. It does not model the
// two things only a real disk produces: a lost change, and the removal of dir
// itself, so the channel closes on ctx alone.
func (m *Mem) Watch(ctx context.Context, dir string, subdirs []string) (<-chan string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkFault("Watch", dir); err != nil {
		return nil, err
	}
	if !m.dirs[dir] {
		return nil, fmt.Errorf("vfs.Watch: %w: %s", os.ErrNotExist, dir)
	}

	w := &memWatch{dirs: map[string]bool{dir: true}, wake: make(chan struct{}, 1)}
	for _, name := range subdirs {
		w.dirs[filepath.Join(dir, name)] = true
	}
	m.watches[w] = struct{}{}

	changes := make(chan string)
	go func() {
		defer close(changes)
		defer func() {
			m.mu.Lock()
			delete(m.watches, w)
			m.mu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			m.mu.Lock()
			pending := w.pending
			w.pending = nil
			m.mu.Unlock()
			for _, path := range pending {
				select {
				case changes <- path:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return changes, nil
}

// changed queues path for every watch on its directory. Must be called with
// m.mu held.
func (m *Mem) changed(path string) {
	for w := range m.watches {
		if !w.dirs[filepath.Dir(path)] {
			continue
		}
		w.pending = append(w.pending, path)
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// compile-time check that Mem satisfies FS.
var _ FS = (*Mem)(nil)
