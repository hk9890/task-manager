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
// sdk/tasks holds whole. Each rule binds a file if it binds on any shipped
// platform (integrationTagUse):
//
//   - a file that builds on no shipped platform, with the tag or without, fails:
//     its constraint is wrong and its tests never run;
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
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") || ignoredByGo(d.Name()) {
			return err
		}
		slashPath := filepath.ToSlash(path)
		checked++
		use, err := integrationTagUseOf(path)
		if err != nil {
			return err
		}
		if !use.withoutTag && !use.onlyWithTag {
			t.Errorf("%s builds on no shipped platform, with or without the integration tag: its build constraint is wrong (%s)", repoPath(path), rule)
			return nil
		}
		if use.onlyWithTag {
			inSeam := false
			for _, seam := range seamPackages {
				inSeam = inSeam || filepath.ToSlash(filepath.Dir(path)) == seam
			}
			if !strings.HasSuffix(path, "_l3_test.go") && !inSeam && !costTaggedL2[slashPath] {
				t.Errorf("%s builds only with the integration tag but is not named *_l3_test.go (%s)", repoPath(path), rule)
			}
		}
		if !use.withoutTag {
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

// integrationTagUse says how the shipped platforms build a test file. A
// platform is a GOOS/GOARCH pair .goreleaser.yaml builds, with the race tag
// (which -race sets) and without, and with cgo and without. Each platform is
// judged on its own, and the host's own settings take no part, so every host
// gives the same verdict.
type integrationTagUse struct {
	withoutTag  bool // some platform builds the file without the integration tag
	onlyWithTag bool // some platform builds it with the tag and not without
}

// integrationTagUseOf reports how the shipped platforms build the file. A file
// that builds on none has both fields false.
func integrationTagUseOf(path string) (integrationTagUse, error) {
	var use integrationTagUse
	dir, name := filepath.Split(path)
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			for _, tags := range [][]string{nil, {"race"}} {
				for _, cgo := range []bool{false, true} {
					ctxt := build.Default
					ctxt.GOOS, ctxt.GOARCH, ctxt.CgoEnabled, ctxt.ToolTags = goos, goarch, cgo, nil
					ctxt.BuildTags = tags
					without, err := ctxt.MatchFile(dir, name)
					if err != nil {
						return use, err
					}
					ctxt.BuildTags = append([]string{"integration"}, tags...)
					with, err := ctxt.MatchFile(dir, name)
					if err != nil {
						return use, err
					}
					use.withoutTag = use.withoutTag || without
					use.onlyWithTag = use.onlyWithTag || (with && !without)
				}
			}
		}
	}
	return use, nil
}

// ignoredByGo reports whether go build and go test skip the file for its name.
func ignoredByGo(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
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
