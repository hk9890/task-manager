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
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestTestLayout_DiskTestsFollowConventions enforces the test-layer file rules of
// docs/TESTING.md § Conventions over every test file of the sdk module, which
// sdk/tasks holds whole. Each rule binds a file if it binds for some setting
// of the other build tags (integrationTagUse):
//
//   - a file whose constraint needs the integration tag for some settings and
//     not for others fails: make it need the tag always or never;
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
		if use.withoutTag && use.onlyWithTag {
			t.Errorf("%s builds without the integration tag for some settings of its other build tags and only with it for others; make its build constraint need the tag always or never (%s)", repoPath(path), rule)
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

// TestTestLayout_WhiteBoxStoresComeFromNewMemStore enforces the store fixture
// rule of docs/TESTING.md § Conventions: a `package tasks` test takes its store
// from newMemStore. Each function that builds one itself is in mayBuildAStore
// with its reason, and each entry of mayBuildAStore names such a function.
func TestTestLayout_WhiteBoxStoresComeFromNewMemStore(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	mayBuildAStore := map[string]string{
		"memstore_test.go newMemStore": "the shared fixture itself",

		"global_hooks_test.go globalHookStore":                                "its environment has a user home with a global config",
		"global_hooks_test.go TestStoreHooks_AbsentHomeIsNotAnError":          "the absent home is the subject",
		"hookrun_test.go TestHookDir_FallsBackWhenTheProjectRootIsGone":       "its project root is outside the store directory",
		"hookrun_test.go TestHookDir_IsTheProjectRootWhenItExists":            "its project root is outside the store directory",
		"packages_test.go chainStore":                                         "its environment has a user home with hook packages",
		"resolve_test.go makeStore":                                           "it puts several stores, local and central, on one disk",
		"spec_storage_conformance_test.go TestSpec_Storage_PrefixLengthBound": "the prefix bound is the subject",
	}
	files, err := filepath.Glob(filepath.Join(sdkTasksDir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	builds := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name.Name != "tasks" {
			continue
		}
		for _, decl := range f.Decls {
			site := filepath.Base(path)
			if fn, ok := decl.(*ast.FuncDecl); ok {
				site += " " + fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok || id.Name != "InitWithVFS" && id.Name != "initWithSeams" && id.Name != "initData" {
					return true
				}
				builds[site] = true
				if mayBuildAStore[site] == "" {
					t.Errorf("%s: %s builds its own store with %s: use newMemStore, or add it to mayBuildAStore with the reason it cannot (%s)", fset.Position(id.Pos()), site, id.Name, rule)
				}
				return true
			})
		}
	}
	for site := range mayBuildAStore {
		if !builds[site] {
			t.Errorf("mayBuildAStore names %q, which builds no store: remove the entry (%s)", site, rule)
		}
	}
}

// TestTestLayout_ClockIsSetAtConstruction enforces the clock rule of
// docs/TESTING.md § Conventions: no test assigns the clock of a built store.
func TestTestLayout_ClockIsSetAtConstruction(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(sdkTasksDir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("found no test file in %s: the check checked nothing", sdkTasksDir)
	}
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "now" {
					t.Errorf("%s sets a clock after construction: pass WithClock to the constructor, with a closure whose state the test moves (docs/TESTING.md#conventions)", fset.Position(sel.Pos()))
				}
			}
			return true
		})
	}
}

// repoPath names a file under sdkTasksDir from the repository root.
func repoPath(path string) string {
	return filepath.ToSlash(filepath.Join("sdk/tasks", path))
}

// integrationTagUse says how a test file's //go:build line uses the
// integration tag. Every other tag in the line (a platform, race, cgo, a Go
// experiment) counts as free, so no host and no platform list decides the
// verdict.
type integrationTagUse struct {
	withoutTag  bool // some setting of the other tags builds the file without the integration tag
	onlyWithTag bool // some setting builds it with the tag and not without
}

// maxOtherTags bounds the tags integrationTagUseOf tries: it tries 2^n
// settings of n tags.
const maxOtherTags = 16

// integrationTagUseOf tries every setting of the other tags in the file's
// //go:build line, with the integration tag and without. A file with no line
// builds without the tag.
func integrationTagUseOf(path string) (integrationTagUse, error) {
	expr, err := goBuildConstraint(path)
	if err != nil || expr == nil {
		return integrationTagUse{withoutTag: true}, err
	}
	tagSet := map[string]bool{}
	collectTags(expr, tagSet)
	delete(tagSet, "integration")
	if len(tagSet) > maxOtherTags {
		return integrationTagUse{}, fmt.Errorf("%s: its //go:build line names %d tags besides integration, more than the %d this check tries", path, len(tagSet), maxOtherTags)
	}
	var tags []string
	for tag := range tagSet {
		tags = append(tags, tag)
	}
	var use integrationTagUse
	for setting := 0; setting < 1<<len(tags); setting++ {
		builds := func(integration bool) bool {
			return expr.Eval(func(tag string) bool {
				if tag == "integration" {
					return integration
				}
				return setting&(1<<slices.Index(tags, tag)) != 0
			})
		}
		without, with := builds(false), builds(true)
		use.withoutTag = use.withoutTag || without
		use.onlyWithTag = use.onlyWithTag || (with && !without)
	}
	return use, nil
}

// goBuildConstraint returns the file's //go:build expression, or nil when the
// file has none before its package clause.
func goBuildConstraint(path string) (constraint.Expr, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return nil, nil
		}
		if constraint.IsGoBuild(line) {
			expr, err := constraint.Parse(line)
			if err != nil {
				return nil, fmt.Errorf("%s: parsing //go:build line: %w", path, err)
			}
			return expr, nil
		}
	}
	return nil, nil
}

// collectTags adds every tag the expression names to tags.
func collectTags(expr constraint.Expr, tags map[string]bool) {
	switch expr := expr.(type) {
	case *constraint.TagExpr:
		tags[expr.Tag] = true
	case *constraint.NotExpr:
		collectTags(expr.X, tags)
	case *constraint.AndExpr:
		collectTags(expr.X, tags)
		collectTags(expr.Y, tags)
	case *constraint.OrExpr:
		collectTags(expr.X, tags)
		collectTags(expr.Y, tags)
	}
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

// TestTestLayout_TestNamesNameABehaviour enforces the naming rule of
// docs/TESTING.md § Conventions over every test file of the sdk module: a test
// function is TestSubject_Behaviour. TestMain is no test.
func TestTestLayout_TestNamesNameABehaviour(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("found no test file: the check checked nothing")
	}
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name == "TestMain" {
				continue
			}
			if subject, ok := strings.CutPrefix(fn.Name.Name, "Test"); ok && !strings.Contains(subject, "_") {
				t.Errorf("%s: %s names no behaviour: rename it Test<Subject>_<Behaviour> (%s)", fset.Position(fn.Pos()), fn.Name.Name, rule)
			}
		}
	}
}
