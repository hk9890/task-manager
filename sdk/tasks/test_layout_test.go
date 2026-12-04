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

package tasks_test

import (
	"go/build/constraint"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestTestLayout_DiskTestsFollowConventions enforces the test-layer file rules of
// docs/TESTING.md § Conventions over every test file of the sdk module, which
// sdk/tasks holds whole:
//
//   - a file behind the integration tag is named *_l3_test.go, unless it sits in
//     a seam package or is cost-tagged L2 (costTaggedL2);
//   - a file without the integration tag creates no temp directory, so the
//     default suite stays disk-free, except the isolated home of TestMain
//     (isolatedHome).
func TestTestLayout_DiskTestsFollowConventions(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	seamPackages := []string{"internal/vfs", "internal/exec", "internal/env"}
	costTaggedL2 := map[string]bool{
		// Fills a relation list to its 256-item bound twice; see its file comment.
		"edge_bounds_slow_test.go": true,
	}
	isolatedHome := map[string]bool{
		// TestMain pins TASKMGR_HOME at an empty temp directory, so no test reads
		// the developer's ~/.taskmgr; see its comment.
		"main_test.go": true,
	}
	tempDirCall := regexp.MustCompile(`\.TempDir\(|os\.MkdirTemp\(|os\.CreateTemp\(`)

	checked := 0
	err := filepath.WalkDir(sdkTasksDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		if requiresIntegrationTag(t, path, src) {
			inSeam := false
			for _, seam := range seamPackages {
				inSeam = inSeam || filepath.Dir(path) == seam
			}
			if !strings.HasSuffix(path, "_l3_test.go") && !inSeam && !costTaggedL2[path] {
				t.Errorf("%s is behind the integration tag but not named *_l3_test.go (%s)", repoPath(path), rule)
			}
			return nil
		}
		if tempDirCall.Match(src) && !isolatedHome[path] {
			t.Errorf("%s creates a temp directory without the integration tag; move the test to an *_l3_test.go file (%s)", repoPath(path), rule)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
	if checked == 0 {
		t.Fatalf("found no test file under %s: the check checked nothing", sdkTasksDir)
	}
}

// repoPath names a file under sdkTasksDir from the repository root.
func repoPath(path string) string {
	return filepath.ToSlash(filepath.Join("sdk/tasks", path))
}

// requiresIntegrationTag reports whether the file's //go:build line names the
// integration tag.
func requiresIntegrationTag(t *testing.T, path string, src []byte) bool {
	t.Helper()
	for _, line := range strings.Split(string(src), "\n") {
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			t.Errorf("%s: parse %q: %v", path, line, err)
			return false
		}
		return namesTag(expr, "integration")
	}
	return false
}

func namesTag(expr constraint.Expr, tag string) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return e.Tag == tag
	case *constraint.NotExpr:
		return namesTag(e.X, tag)
	case *constraint.AndExpr:
		return namesTag(e.X, tag) || namesTag(e.Y, tag)
	case *constraint.OrExpr:
		return namesTag(e.X, tag) || namesTag(e.Y, tag)
	}
	return false
}
