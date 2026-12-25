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

package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain pins TASKMGR_HOME at an empty temp directory for the whole test
// binary — the in-process Run tests and, because a forked binary inherits the
// environment, the L4 subprocess tests too — and keeps in-process Runs from
// starting a background sync.
//
// A store reads the per-user config on its first write, to inherit global hooks
// (HOOK-SPEC §3.5). Without this the suite would read whatever the developer has
// in ~/.taskmgr/config.yaml, so one machine-wide gate on a contributor's laptop
// would fail tests that pass in CI. The central-store tests set their own
// TASKMGR_HOME after this one, which still wins.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "taskmgr-home-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TASKMGR_HOME", home); err != nil {
		panic(err)
	}
	// The tests run git, and the developer's config could sign, convert or hook
	// their commits. A temp directory behind a symlink, the default on macOS,
	// would differ from the canonical project path that the commands print.
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		panic(err)
	}
	for name, value := range map[string]string{"TASKMGR_TEST_BIN_DIR": home, "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "TMPDIR": tmp} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	// In this process the executable is the test binary, so a real background
	// sync would run the whole suite again. A test that counts the starts sets
	// its own.
	startSync = func() error { return nil }
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
