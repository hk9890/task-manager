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
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestTestLayout_ForkingTestsFollowConventions enforces the cmd/ half of the
// test-layer file rules of docs/TESTING.md § Conventions: a file that builds
// only with the integration tag and holds a test, benchmark or fuzz target is
// named *_cli_test.go, or spec_*_conformance_test.go for a spec conformance
// suite, and a *_cli_test.go file carries the tag. A tagged file with no test,
// such as a helper, may have any name.
func TestTestLayout_ForkingTestsFollowConventions(t *testing.T) {
	const rule = "docs/TESTING.md#conventions"
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("found no test file in cmd/: the check checked nothing")
	}
	for _, name := range files {
		integrationOnly, err := buildsOnlyWithIntegrationTag(name)
		if err != nil {
			t.Fatal(err)
		}
		forkName := strings.HasSuffix(name, "_cli_test.go") || isSpecConformanceSuite(name)
		if !integrationOnly && strings.HasSuffix(name, "_cli_test.go") {
			t.Errorf("cmd/%s is named *_cli_test.go but builds without the integration tag (%s)", name, rule)
		}
		if !integrationOnly || forkName {
			continue
		}
		hasTest, err := declaresTest(name)
		if err != nil {
			t.Fatal(err)
		}
		if hasTest {
			t.Errorf("cmd/%s builds only with the integration tag but is not named *_cli_test.go (%s)", name, rule)
		}
	}
}

func isSpecConformanceSuite(name string) bool {
	return strings.HasPrefix(name, "spec_") && strings.HasSuffix(name, "_conformance_test.go")
}

// buildsOnlyWithIntegrationTag reports whether the file is in the build with
// the integration tag and out of it without, on this platform.
func buildsOnlyWithIntegrationTag(path string) (bool, error) {
	without, with := build.Default, build.Default
	without.BuildTags = nil
	with.BuildTags = []string{"integration"}
	dir, name := filepath.Split(path)
	inWithout, err := without.MatchFile(dir, name)
	if err != nil {
		return false, err
	}
	inWith, err := with.MatchFile(dir, name)
	return inWith && !inWithout, err
}

// testFuncRE matches the names go test runs: Test, Benchmark or Fuzz, then
// nothing or a character that is not a lowercase letter.
var testFuncRE = regexp.MustCompile(`^(Test|Benchmark|Fuzz)([^a-z]|$)`)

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
