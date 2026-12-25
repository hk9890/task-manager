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

//go:build integration

// L3 for osFS.LockDir: what the lock on the directory adds to the lock on the
// file in it.
package vfs_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

func TestLockDir_LockFileDeleted_StillExcludes(t *testing.T) {
	fs, dir := vfs.NewOS(), t.TempDir()
	unlock, err := fs.LockDir(dir, ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ".lock")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := fs.TryLockDir(dir, ".lock"); ok || err != nil {
		t.Errorf("TryLockDir while held = %v, %v; want not ok", ok, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	again, ok, err := fs.TryLockDir(dir, ".lock")
	if !ok || err != nil {
		t.Fatalf("TryLockDir after the release = %v, %v; want the lock", ok, err)
	}
	_ = again()
}

// A version of taskmgr that locks only the file must still be kept out, and
// keep others out.
func TestLockDir_ExcludesAHolderOfTheFileAlone(t *testing.T) {
	fs, dir := vfs.NewOS(), t.TempDir()
	file := filepath.Join(dir, ".lock")
	unlock, err := fs.Lock(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := fs.TryLockDir(dir, ".lock"); ok || err != nil {
		t.Errorf("TryLockDir while the file is locked = %v, %v; want not ok", ok, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock, err = fs.LockDir(dir, ".lock")
	if err != nil {
		t.Fatalf("LockDir after a refused try: %v", err)
	}
	if _, ok, err := fs.TryLock(file); ok || err != nil {
		t.Errorf("TryLock on the file while the directory is locked = %v, %v; want not ok", ok, err)
	}
	_ = unlock()
}

func TestLockDir_DirectoryMovedDuringTheWait_ErrDirMoved(t *testing.T) {
	fs, dir := vfs.NewOS(), filepath.Join(t.TempDir(), "store")
	for name, replace := range map[string]bool{"gone": false, "replaced": true} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		unlock, err := fs.LockDir(dir, ".lock")
		if err != nil {
			t.Fatal(err)
		}
		waited := make(chan error, 1)
		go func() {
			_, err := fs.LockDir(dir, ".lock")
			waited <- err
		}()
		select {
		case err := <-waited:
			t.Fatalf("%s: LockDir did not wait: %v", name, err)
		case <-time.After(100 * time.Millisecond):
		}
		if err := os.Rename(dir, dir+"-"+name); err != nil {
			t.Fatal(err)
		}
		if replace {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := unlock(); err != nil {
			t.Fatal(err)
		}
		if err := <-waited; !errors.Is(err, vfs.ErrDirMoved) {
			t.Errorf("%s: LockDir after the move = %v, want ErrDirMoved", name, err)
		}
	}
}
