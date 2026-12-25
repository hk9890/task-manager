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

// silent_input_test.go — in-process checks that no input, hint or package is
// dropped without a word.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCreate_InputThatHoldsNothing_IsRefused(t *testing.T) {
	isolatedHome(t)
	root := newStore(t)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no body file":  {[]string{"--title", "x", "--description-file", ""}, "no such file"},
		"empty body":    {[]string{"--title", "x", "--description-file", tempFile(t, " \n")}, "empty body"},
		"null blocker":  {[]string{"--from", tempFile(t, "- title: x\n  blocked_by: [~]\n")}, "blocked_by holds an empty item"},
		"empty label":   {[]string{"--from", tempFile(t, "- title: x\n  labels: ['']\n")}, "labels holds an empty item"},
		"empty related": {[]string{"--from", tempFile(t, "- title: x\n  related:\n    -\n")}, "related holds an empty item"},
	} {
		_, errOut, code := run(t, append([]string{"--dir", root, "create"}, tc.args...)...)
		if code != 1 || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: exit %d, stderr %q; want 1 saying %q", name, code, errOut, tc.want)
		}
	}
	if out, _, _ := run(t, "--dir", root, "--json", "list"); strings.TrimSpace(out) != "[]" {
		t.Errorf("a refused create filed an issue: %s", out)
	}
}

func TestDenial_PrintsTheHintsOfTheHooksBeforeIt(t *testing.T) {
	isolatedHome(t)
	root := newStore(t)
	writeCmdPackage(t, storeDataDir(root), "gates", `hooks:
  - id: hint
    event: pre-create
    run: ["sh", "-c", "echo remember the changelog"]
  - id: deny
    event: pre-create
    run: ["sh", "-c", "echo not today; exit 1"]
`)
	if _, errOut, code := run(t, "--dir", root, "package", "add", "--path", "packages/gates"); code != 0 {
		t.Fatalf("package add: %s", errOut)
	}
	_, errOut, code := run(t, "--dir", root, "create", "--title", "x")
	if code != 1 || !strings.Contains(errOut, "hint: remember the changelog") || !strings.Contains(errOut, "not today") {
		t.Errorf("denied create: exit %d, stderr %q; want the hint and the reason", code, errOut)
	}
	out, _, _ := run(t, "--dir", root, "import", "--batch", "--run-hooks", "--file", tempFile(t, `{"title":"x"}`))
	if !strings.Contains(out, "remember the changelog") {
		t.Errorf("denied batch record = %s, want its hints", out)
	}
}

func TestPackageListGlobal_ShowsADefectOfTheFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("use: doc-policy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code := run(t, "package", "list", "--global")
	if code != 0 || !strings.Contains(out, "use:") || !strings.Contains(out, "broken") {
		t.Errorf("package list --global: exit %d, %q; want the broken key", code, out)
	}
}

func TestGuide_SaysWhichRulesItDoesNotHold(t *testing.T) {
	isolatedHome(t)
	root := newStore(t)
	if out, _, _ := run(t, "--dir", root, "guide", "filing"); strings.Contains(out, "NOT IN THIS GUIDE") {
		t.Errorf("the guide of a store without packages names missing rules:\n%s", out)
	}
	config := filepath.Join(storeDataDir(root), "config.yaml")
	for name, tc := range map[string]struct{ config, want string }{
		"package not installed": {"prefix: tst\nuse:\n  - name: rules\n", "package rules, which is missing"},
		"store does not open":   {"prefix: [\n", "does not open"},
	} {
		if err := os.WriteFile(config, []byte(tc.config), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"guide"}, {"guide", "filing"}} {
			out, _, code := run(t, append([]string{"--dir", root}, args...)...)
			if code != 0 || !strings.Contains(out, tc.want) {
				t.Errorf("%s: %v exit %d; want 0 saying %q", name, args, code, tc.want)
			}
		}
	}
}

func TestCommands_NameTheFlagOfTheGroup(t *testing.T) {
	flags := func(command string) string {
		t.Helper()
		out, errOut, code := run(t, "commands", command)
		if code != 0 {
			t.Fatalf("commands %q: %s", command, errOut)
		}
		return out
	}
	for _, command := range []string{"config set", "config list", "package add", "package list"} {
		if !strings.Contains(flags(command), "- name: global") {
			t.Errorf("commands %q does not name --global", command)
		}
	}
	if strings.Contains(flags("package repo add"), "- name: global") {
		t.Error("package repo add names --global, which it refuses")
	}
}
