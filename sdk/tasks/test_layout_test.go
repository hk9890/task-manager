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
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTestLayout_DiskTestsFollowConventions enforces the test-layer file rules of
// docs/TESTING.md § Conventions over every test file of the sdk module, which
// sdk/tasks holds whole:
//
//   - a file that builds only with the integration tag is named *_l3_test.go,
//     unless it sits in a seam package or is cost-tagged L2 (costTaggedL2);
//   - a file that builds without the tag creates no temp directory, so the
//     default suite stays disk-free, except in TestMain of main_test.go, which
//     isolates TASKMGR_HOME.
func TestTestLayout_DiskTestsFollowConventions(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	seamPackages := []string{"internal/vfs", "internal/exec", "internal/env"}
	costTaggedL2 := map[string]bool{
		// Fills a relation list to its 256-item bound twice; see its file comment.
		"edge_bounds_slow_test.go": true,
	}

	checked := 0
	err := filepath.WalkDir(sdkTasksDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		slashPath := filepath.ToSlash(path)
		checked++
		inWithout, inWith, err := buildsWithAndWithoutIntegrationTag(path)
		if err != nil {
			return err
		}
		if !inWithout && !inWith {
			// No suite on this platform builds the file; the platform it builds
			// on checks it.
			return nil
		}
		if !inWithout {
			inSeam := false
			for _, seam := range seamPackages {
				inSeam = inSeam || filepath.ToSlash(filepath.Dir(path)) == seam
			}
			if !strings.HasSuffix(path, "_l3_test.go") && !inSeam && !costTaggedL2[slashPath] {
				t.Errorf("%s builds only with the integration tag but is not named *_l3_test.go (%s)", repoPath(path), rule)
			}
			return nil
		}
		creates, err := createsTempDir(path, slashPath == "main_test.go")
		if err != nil {
			return err
		}
		if creates {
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

// buildsWithAndWithoutIntegrationTag reports whether the file is in the build
// without the integration tag and with it, on this platform.
func buildsWithAndWithoutIntegrationTag(path string) (inWithout, inWith bool, err error) {
	without, with := build.Default, build.Default
	without.BuildTags = nil
	with.BuildTags = []string{"integration"}
	dir, name := filepath.Split(path)
	inWithout, err = without.MatchFile(dir, name)
	if err != nil {
		return false, false, err
	}
	inWith, err = with.MatchFile(dir, name)
	return inWithout, inWith, err
}

// createsTempDir reports whether the file calls TempDir (testing's or
// storetest's), os.MkdirTemp or os.CreateTemp. Comments and strings do not
// count. With exemptTestMain, calls inside TestMain are skipped.
func createsTempDir(path string, exemptTestMain bool) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		return false, err
	}
	creates := false
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && exemptTestMain && fn.Recv == nil && fn.Name.Name == "TestMain" {
			continue
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := sel.X.(*ast.Ident)
			fromOS := pkg != nil && pkg.Name == "os"
			switch sel.Sel.Name {
			case "TempDir":
				creates = creates || !fromOS // os.TempDir only names the directory
			case "MkdirTemp", "CreateTemp":
				creates = creates || fromOS
			}
			return true
		})
	}
	return creates, nil
}
