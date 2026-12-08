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
// only with the integration tag and holds a test, benchmark, fuzz target or
// example is named *_cli_test.go, or is the CLI spec conformance suite
// (spec_cli_conformance_test.go), and a *_cli_test.go file carries the tag. A
// tagged file with no test, such as a helper, may have any name. A file builds
// if any shipped platform builds it (buildsWithoutAndWithIntegrationTag), so
// every host gives the same verdict, and a file that builds on none fails.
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
		inWithout, inWith, err := buildsWithoutAndWithIntegrationTag(name)
		if err != nil {
			t.Fatal(err)
		}
		if !inWithout && !inWith {
			t.Errorf("cmd/%s builds on no shipped platform, with or without the integration tag: its build constraint is wrong (%s)", name, rule)
			continue
		}
		integrationOnly := !inWithout
		forkName := strings.HasSuffix(name, "_cli_test.go") || name == "spec_cli_conformance_test.go"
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

// buildsWithoutAndWithIntegrationTag reports whether some shipped platform
// builds the file without the integration tag, and whether some builds it with
// the tag. The platforms are the GOOS/GOARCH pairs .goreleaser.yaml builds, each
// with and without the race tag, which -race sets.
func buildsWithoutAndWithIntegrationTag(path string) (inWithout, inWith bool, err error) {
	dir, name := filepath.Split(path)
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			for _, tags := range [][]string{nil, {"race"}} {
				ctxt := build.Default
				ctxt.GOOS, ctxt.GOARCH = goos, goarch
				ctxt.BuildTags = tags
				in, err := ctxt.MatchFile(dir, name)
				if err != nil {
					return false, false, err
				}
				inWithout = inWithout || in
				ctxt.BuildTags = append([]string{"integration"}, tags...)
				in, err = ctxt.MatchFile(dir, name)
				if err != nil {
					return false, false, err
				}
				inWith = inWith || in
			}
		}
	}
	return inWithout, inWith, nil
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
