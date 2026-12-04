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

//go:build unix && integration

package exec

import (
	"path/filepath"
	"strings"
	"testing"
)

// The two OS-runner tests that need a real directory, held behind the
// integration tag so the default suite stays disk-free (docs/TESTING.md).

func TestOSRunner_WorkingDir(t *testing.T) {
	dir := t.TempDir()
	r := NewOS()
	res := r.Run(Spec{Argv: []string{"sh", "-c", "pwd"}, Dir: dir})
	// macOS /tmp is a symlink to /private/tmp; compare resolved suffix.
	got := strings.TrimSpace(string(res.Stdout))
	if !strings.HasSuffix(got, filepath.Base(dir)) {
		t.Fatalf("pwd = %q, want a dir ending in %q", got, filepath.Base(dir))
	}
}

// A spawn that fails for another reason must not read as a missing binary.
func TestOSRunner_SpawnErrorMissingDirIsNotNotFound(t *testing.T) {
	res := NewOS().Run(Spec{Argv: []string{"sh", "-c", "true"}, Dir: filepath.Join(t.TempDir(), "missing")})
	if res.Category != SpawnError || res.NotFound {
		t.Fatalf("category=%v NotFound=%v, want a SpawnError that is not NotFound", res.Category, res.NotFound)
	}
}
