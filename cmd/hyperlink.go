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

// hyperlink.go — the one place the human output decides whether an issue id is
// written as a terminal hyperlink, and writes it (CLI-SPEC "Terminal links",
// decision 0014). Every human renderer names an issue id through issueLink;
// the JSON and Mermaid output never call it.

package cmd

import (
	"io"
	"os"
	"runtime"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// hyperlinks is whether this invocation's stdout takes hyperlinks. setOutput
// decides it with the writers, once per Run.
var hyperlinks bool

// isTerminal reports whether w is a terminal. Tests replace it: their writers
// are buffers, and the tree has no pseudo-terminal to hand one.
var isTerminal = terminalFile

// terminalFile reports whether w is a character device. That is a terminal,
// except for /dev/null, where output that nobody reads may carry hyperlinks.
func terminalFile(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// hyperlinksWanted decides whether output to a terminal carries hyperlinks.
// NO_COLOR (no-color.org: any non-empty value) and TASKMGR_NO_LINKS turn them
// off for a terminal that prints the escape sequence as text, and so does
// TERM=dumb. A coding agent may run its commands in a pseudo-terminal and
// would read the escape bytes, so a harness marker turns them off too. Windows
// gets none: Go leaves the console's escape processing off, and a console
// with it off prints the sequence.
func hyperlinksWanted(terminal bool, goos string, getenv func(string) string) bool {
	switch {
	case !terminal,
		getenv("NO_COLOR") != "",
		envSet(getenv("TASKMGR_NO_LINKS")),
		getenv("TERM") == "dumb",
		agentMarked(getenv),
		goos == "windows":
		return false
	}
	return true
}

// decideHyperlinks sets hyperlinks for output to w.
func decideHyperlinks(w io.Writer) {
	hyperlinks = hyperlinksWanted(isTerminal(w), runtime.GOOS, getenv)
}

// issueLink is how the human output names the issue id of store: an OSC 8
// hyperlink to its issue link, whose visible text is the bare id, so a copied
// id stays bare. A local store has no registry name and so no link: its ids,
// and all ids when stdout takes no hyperlinks, are written bare.
func issueLink(store, id string) string {
	if !hyperlinks || store == "" {
		return id
	}
	url := tasks.Link{Store: store, Kind: tasks.LinkIssue, ID: id}.String()
	return "\x1b]8;;" + url + "\x1b\\" + id + "\x1b]8;;\x1b\\"
}
