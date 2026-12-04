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
	"regexp"
	"strings"
	"testing"
)

// TestUserGuide_NamesOnlyRealFlags fails if docs/user-guide or README.md names a
// taskmgr flag no command in the live tree defines. A reader copies these
// examples, so a renamed or removed flag leaves a command that fails.
func TestUserGuide_NamesOnlyRealFlags(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "docs", "user-guide", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, filepath.Join("..", "README.md"))

	defined := definedFlags()
	checked := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, ".."+string(filepath.Separator)))
		for _, f := range taskmgrFlagsIn(string(data)) {
			checked++
			if !defined[f.name] {
				t.Errorf("%s:%d names --%s, which no taskmgr command defines — fix the doc or the flag", name, f.line, f.name)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("found no taskmgr flag in %d files: the scan is broken", len(paths))
	}
}

// docFlag is one flag a doc names, by name without dashes and 1-based line.
type docFlag struct {
	name string
	line int
}

var (
	codeFenceRE = regexp.MustCompile("^\\s*(```|~~~)")
	codeSpanRE  = regexp.MustCompile("`([^`]+)`")
)

// taskmgrFlagsIn returns the flags a Markdown text names as taskmgr flags: those
// after `taskmgr ` on a line of a code block (and its `\` continuation lines),
// those after `taskmgr ` in a code span, and a code span that starts with a flag.
// A flag after a pipe, `;`, `&&` or `)` belongs to another program and is not
// returned, nor is a flag of a line or span that does not run taskmgr.
func taskmgrFlagsIn(text string) []docFlag {
	var out []docFlag
	add := func(segment string, line int) {
		for _, m := range guideFlagRE.FindAllString(segment, -1) {
			out = append(out, docFlag{name: strings.TrimPrefix(m, "--"), line: line})
		}
	}

	inFence, continued := false, false
	for i, line := range strings.Split(text, "\n") {
		n := i + 1
		if codeFenceRE.MatchString(line) {
			inFence, continued = !inFence, false
			continue
		}
		if inFence {
			segment, ok := line, continued
			if at := strings.Index(line, "taskmgr "); at >= 0 {
				segment, ok = line[at:], true
			}
			if !ok {
				continue
			}
			command, cut := taskmgrCommand(segment)
			add(command, n)
			continued = !cut && strings.HasSuffix(strings.TrimSpace(command), `\`)
			continue
		}
		for _, m := range codeSpanRE.FindAllStringSubmatch(line, -1) {
			span := m[1]
			switch {
			case strings.HasPrefix(span, "taskmgr "):
				command, _ := taskmgrCommand(span)
				add(command, n)
			case strings.HasPrefix(span, "--"):
				add(guideFlagRE.FindString(span), n)
			}
		}
	}
	return out
}

// taskmgrCommand returns segment up to the first pipe, `;`, `&&` or `)`, and
// whether it cut anything off.
func taskmgrCommand(segment string) (string, bool) {
	if end := strings.IndexAny(segment, "|;&)"); end >= 0 {
		return segment[:end], true
	}
	return segment, false
}
