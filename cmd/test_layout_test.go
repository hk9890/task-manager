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
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestTestLayout_ForkingTestsFollowConventions enforces the cmd/ half of the
// test-layer file rules of docs/TESTING.md § Conventions: a file that builds
// only with the integration tag and holds a test, benchmark, fuzz target or
// example is named *_cli_test.go, or is the CLI spec conformance suite
// (spec_cli_conformance_test.go), and a *_cli_test.go file carries the tag. A
// tagged file with no test, such as a helper, may have any name. Each rule
// binds a file if it binds for some setting of the other build tags
// (integrationTagUse), and a file whose constraint needs the integration tag
// for some settings and not for others fails.
//
// Each tagged file with a test is in mayFork with its reason, and each entry
// of mayFork names such a file.
func TestTestLayout_ForkingTestsFollowConventions(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	const notMovedYet = "output or store effect is the subject; not moved in-process yet"
	mayFork := map[string]string{
		"comment_cli_test.go":          "a file size limit of the shell cuts a write short",
		"import_cli_test.go":           "stdin",
		"lock_cli_test.go":             "processes contend for the store lock",
		"pkgrepo_cli_test.go":          "a signal ends taskmgr, and the run has no terminal",
		"spec_cli_conformance_test.go": "exit codes as the shell sees them",
		"sync_cli_test.go":             "runs git against a remote; it does not fork taskmgr",

		"central_cli_test.go":          notMovedYet,
		"create_from_hook_cli_test.go": notMovedYet,
		"creator_cli_test.go":          notMovedYet,
		"guide_cli_test.go":            notMovedYet,
		"hook_cli_test.go":             notMovedYet,
		"mutate_cli_test.go":           notMovedYet,
		"nostore_cli_test.go":          notMovedYet,
		"overflow_cli_test.go":         notMovedYet,
		"rel_deferred_cli_test.go":     notMovedYet,
		"reopen_cli_test.go":           notMovedYet,
		"store_move_cli_test.go":       notMovedYet,
	}
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("found no test file in cmd/: the check checked nothing")
	}
	taggedWithTest := map[string]bool{}
	for _, name := range files {
		if ignoredByGo(name) {
			continue
		}
		use, err := integrationTagUseOf(name)
		if err != nil {
			t.Fatal(err)
		}
		if use.withoutTag && use.onlyWithTag {
			t.Errorf("cmd/%s builds without the integration tag for some settings of its other build tags and only with it for others; make its build constraint need the tag always or never (%s)", name, rule)
			continue
		}
		forkName := strings.HasSuffix(name, "_cli_test.go") || name == "spec_cli_conformance_test.go"
		if use.withoutTag && strings.HasSuffix(name, "_cli_test.go") {
			t.Errorf("cmd/%s is named *_cli_test.go but builds without the integration tag (%s)", name, rule)
		}
		if !use.onlyWithTag {
			continue
		}
		hasTest, err := declaresTest(name)
		if err != nil {
			t.Fatal(err)
		}
		if !hasTest {
			continue
		}
		taggedWithTest[name] = true
		if !forkName {
			t.Errorf("cmd/%s builds only with the integration tag but is not named *_cli_test.go (%s)", name, rule)
		}
		if mayFork[name] == "" {
			t.Errorf("cmd/%s is not in mayFork: write its tests in-process, or add the file with the reason it must fork (%s)", name, rule)
		}
	}
	for name := range mayFork {
		if !taggedWithTest[name] {
			t.Errorf("mayFork names cmd/%s, which is no test file behind the integration tag: remove the entry (%s)", name, rule)
		}
	}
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

// testFuncRE matches the names go test runs: Test, Benchmark, Fuzz or Example,
// then nothing or a character that is not a lowercase letter.
var testFuncRE = regexp.MustCompile(`^(Test|Benchmark|Fuzz|Example)([^a-z]|$)`)

// declaresTest reports whether the file declares a function go test runs.
// TestMain is not one.
func declaresTest(path string) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return false, err
	}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name != "TestMain" && testFuncRE.MatchString(fn.Name.Name) {
			return true, nil
		}
	}
	return false, nil
}

// TestTestLayout_TestNamesNameABehaviour enforces the naming rule of
// docs/TESTING.md § Conventions over every test file of cmd/: a test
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
