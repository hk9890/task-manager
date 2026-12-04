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

	"github.com/spf13/cobra"
)

// TestUserGuide_NamesOnlyRealFlags fails if docs/user-guide or README.md gives a
// taskmgr command a flag that command does not define, or names a flag no
// command defines. A reader copies these examples, so a renamed or removed flag
// leaves a command that fails.
func TestUserGuide_NamesOnlyRealFlags(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "docs", "user-guide", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, filepath.Join("..", "README.md"))

	defined := definedFlags() // first: it adds cobra's own commands to the tree
	subcommands := make(map[string]bool)
	for _, c := range rootCmd.Commands() {
		subcommands[c.Name()] = true
		for _, alias := range c.Aliases {
			subcommands[alias] = true
		}
	}
	// Examples a page shows failing on purpose, by file and command words.
	failsOnPurpose := map[string]bool{
		"docs/user-guide/queries.md: list --all --status open --type bug": true,
	}

	checked := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, ".."+string(filepath.Separator)))
		for _, use := range taskmgrUsesIn(string(data), subcommands) {
			if use.args == nil {
				checked++
				if !defined[use.flag] {
					t.Errorf("%s:%d names --%s, which no taskmgr command defines — fix the doc or the flag", name, use.line, use.flag)
				}
				continue
			}
			flags := longFlags(use.args)
			if len(flags) == 0 || strings.HasPrefix(use.args[0], "<") || failsOnPurpose[name+": "+strings.Join(use.args, " ")] {
				continue
			}
			c, rest, err := rootCmd.Find(use.args)
			// Find accepts a word it does not know below a group, so a group
			// that runs nothing itself must be followed by a flag or nothing.
			if err != nil || (c.HasSubCommands() && !c.Runnable() && len(rest) > 0 && !strings.HasPrefix(rest[0], "-")) {
				t.Errorf("%s:%d runs taskmgr %s, which names no command — fix the doc", name, use.line, strings.Join(use.args, " "))
				continue
			}
			for _, flag := range flags {
				checked++
				if !definesFlag(c, flag) {
					t.Errorf("%s:%d gives %q the flag --%s, which it does not define — fix the doc or the flag", name, use.line, c.CommandPath(), flag)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatalf("found no taskmgr flag in %d files: the scan is broken", len(paths))
	}
}

// definesFlag reports whether c accepts --name, its own flags and the ones it
// inherits included.
func definesFlag(c *cobra.Command, name string) bool {
	c.InitDefaultHelpFlag()
	return c.LocalFlags().Lookup(name) != nil || c.InheritedFlags().Lookup(name) != nil
}

var flagNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]+$`)

// longFlags returns the names of the --flags among args, up to a bare "--".
func longFlags(args []string) []string {
	var out []string
	for _, a := range args {
		if a == "--" {
			break
		}
		name, ok := strings.CutPrefix(a, "--")
		if !ok {
			continue
		}
		name, _, _ = strings.Cut(name, "=")
		if flagNameRE.MatchString(name) {
			out = append(out, name)
		}
	}
	return out
}

// docUse is one taskmgr use a doc shows, at its 1-based line: a command with
// its words after `taskmgr` in args, or, with args nil, a lone --flag in a
// prose code span.
type docUse struct {
	line int
	args []string
	flag string
}

var (
	codeFenceRE = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	codeSpanRE  = regexp.MustCompile("`([^`]+)`")
	envAssignRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	heredocRE   = regexp.MustCompile(`(?:^|[^<])<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)
)

// taskmgrUsesIn returns the taskmgr uses a Markdown text shows. In a code block
// a command is taskmgr where `taskmgr` is its first word; a line that ends in
// `\` continues on the next, and a heredoc body is data, not commands. In prose
// a code span is a taskmgr command where its first word is `taskmgr` or one of
// subcommands, and a span that starts with `--` names lone flags.
func taskmgrUsesIn(text string, subcommands map[string]bool) []docUse {
	var out []docUse
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	fence, heredoc := "", ""
	for i := 0; i < len(lines); i++ {
		n := i + 1
		line := lines[i]
		if heredoc != "" {
			if strings.TrimSpace(line) == heredoc {
				heredoc = ""
			}
			continue
		}
		if m := codeFenceRE.FindStringSubmatch(line); m != nil {
			// A fence closes only on a run of its own character, at least as long.
			trimmed := strings.TrimSpace(line)
			switch {
			case fence == "":
				fence = m[1]
			case strings.Trim(trimmed, fence[:1]) == "" && len(trimmed) >= len(fence):
				fence = ""
			}
			continue
		}
		if fence != "" {
			for strings.HasSuffix(line, `\`) && i+1 < len(lines) && !codeFenceRE.MatchString(lines[i+1]) {
				i++
				line = strings.TrimSuffix(line, `\`) + " " + lines[i]
			}
			if m := heredocRE.FindStringSubmatch(line); m != nil {
				heredoc = m[1]
			}
			for _, words := range shellCommands(line) {
				if len(words) > 0 && words[0] == "taskmgr" {
					out = append(out, docUse{line: n, args: words[1:]})
				}
			}
			continue
		}
		for _, m := range codeSpanRE.FindAllStringSubmatch(line, -1) {
			span := m[1]
			if strings.HasPrefix(span, "--") {
				for _, flag := range longFlags(strings.Fields(span)) {
					out = append(out, docUse{line: n, flag: flag})
				}
				continue
			}
			for _, words := range shellCommands(span) {
				switch {
				case len(words) == 0:
				case words[0] == "taskmgr":
					out = append(out, docUse{line: n, args: words[1:]})
				case subcommands[words[0]]:
					out = append(out, docUse{line: n, args: words})
				}
			}
		}
	}
	return out
}

// shellCommands splits one shell line into its simple commands, each as its
// words with quotes removed. A command ends at an unquoted `|`, `&`, `;`, `(`,
// `)` or `$(`; a `#` that starts a word ends the line. A leading `$ ` prompt and
// leading VAR=value assignments are dropped from each command. A quote the line
// never closes is prose, such as an apostrophe, and is read as a plain character.
func shellCommands(line string) [][]string {
	commands, open := splitShell(line, 0)
	if open != 0 {
		commands, _ = splitShell(line, open)
	}
	return commands
}

// splitShell is shellCommands with the quote character literal read as a plain
// one. It also returns the quote a line leaves open, or 0.
func splitShell(line string, literal rune) ([][]string, rune) {
	var (
		commands [][]string
		words    []string
		word     strings.Builder
		inWord   bool
		quote    rune
	)
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCommand := func() {
		endWord()
		for len(words) > 0 && (words[0] == "$" || envAssignRE.MatchString(words[0])) {
			words = words[1:]
		}
		if len(words) > 0 {
			commands = append(commands, words)
		}
		words = nil
	}
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
			inWord = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case (r == '\'' || r == '"') && r != literal:
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			endWord()
		case r == '#' && !inWord:
			endCommand()
			return commands, 0
		case r == '&' && i > 0 && (runes[i-1] == '>' || runes[i-1] == '<'):
			word.WriteRune(r) // a redirection such as 2>&1
		case strings.ContainsRune("|&;()", r):
			endCommand()
		case r == '$' && i+1 < len(runes) && runes[i+1] == '(':
			endCommand()
			i++
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	endCommand()
	return commands, quote
}
