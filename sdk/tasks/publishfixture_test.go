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

// publishfixture_test.go — the fixture of the white-box publish tests: a fake
// git, a vfs.Mem that logs its locks, and two central stores over them.
package tasks

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

const publishStores = "/home/stores"

// fakeGit answers the git a publish runs as git would for the state it holds,
// and logs each subcommand into the log the locks are logged into.
type fakeGit struct {
	m         *vfs.Mem
	log       *[]string
	remote    string          // the URL of origin; "" = no origin
	pushURL   string          // what remote get-url --push --all prints, one per line; "" = remote
	asked     []string        // what each ls-remote was given to ask
	head      string          // the ref HEAD points at; "" = detached
	branches  map[string]bool // full refs of branches other than HEAD's that hold a commit
	staged    bool            // add --all finds a change
	commits   int             // commits on HEAD's branch; 0 = unborn
	pushed    string          // refs/remotes/origin/<branch>; "" = never pushed
	reject    bool            // the remote refuses the push: another writer pushed foreignSHA
	remoteTip string          // a tip ls-remote reports in place of pushed, and the push fails
	damaged   bool            // .git exists but git does not accept it; init repairs it
	index     string          // what ls-files --stage -z prints
	side      string          // a commit this work tree has, off HEAD's branch
	fail      map[string]exec.Result
}

func sha(n int) string { return fmt.Sprintf("%040d", n) }

// foreignSHA is a commit another machine pushed: this work tree never had it.
var foreignSHA = strings.Repeat("f", 40)

// remoteTipOrPushed is what ls-remote reports for the branch: remoteTip when
// set, a commit another writer pushed when the remote rejects, else what this
// work tree last pushed.
func (g *fakeGit) remoteTipOrPushed() string {
	switch {
	case g.remoteTip != "":
		return g.remoteTip
	case g.reject:
		return foreignSHA
	}
	return g.pushed
}

// onHEAD reports whether c is one of the commits on HEAD's branch.
func (g *fakeGit) onHEAD(c string) bool {
	for n := 1; n <= g.commits; n++ {
		if c == sha(n) {
			return true
		}
	}
	return false
}

func (g *fakeGit) run(spec exec.Spec) exec.Result {
	args := spec.Argv[1+len(publishGitSettings):]
	*g.log = append(*g.log, "git "+args[0])
	if r, ok := g.fail[args[0]]; ok {
		return r
	}
	switch args[0] {
	case "init":
		_ = g.m.MkdirAll(filepath.Join(spec.Dir, ".git"), 0o755)
		g.head, g.damaged = "refs/heads/master", false
	case "ls-files":
		return exec.Allow(g.index)
	case "symbolic-ref":
		if args[1] == "HEAD" {
			g.head = args[2]
			return exec.Allow("")
		}
		if g.head == "" {
			return exec.Deny(1, "")
		}
		return exec.Allow(g.head + "\n")
	case "config":
		if g.remote == "" {
			return exec.Deny(1, "")
		}
		return exec.Allow(g.remote + "\n")
	case "remote":
		if args[1] == "get-url" {
			return exec.Allow(cmp.Or(g.pushURL, g.remote) + "\n")
		}
		g.remote = args[3]
	case "diff":
		if g.staged {
			return exec.Deny(1, "")
		}
	case "commit":
		g.commits++
		g.staged = false
	case "ls-remote":
		g.asked = append(g.asked, args[1])
		// A deeper ref with the same ending, which ls-remote also lists.
		out := foreignSHA + "\trefs/heads/archive/" + args[2] + "\n"
		if tip := g.remoteTipOrPushed(); tip != "" {
			out += tip + "\t" + args[2] + "\n"
		}
		return exec.Allow(out)
	case "merge-base":
		if !g.onHEAD(args[2]) {
			return exec.Deny(1, "")
		}
	case "rev-parse":
		if args[1] == "--git-dir" {
			if g.damaged {
				return exec.Deny(128, "fatal: not a git repository")
			}
			return exec.Allow(".git\n")
		}
		switch ref := args[3]; {
		case strings.HasSuffix(ref, "^{commit}"):
			if c := strings.TrimSuffix(ref, "^{commit}"); !g.onHEAD(c) && c != g.side {
				return exec.Deny(1, "")
			}
			return exec.Allow(strings.TrimSuffix(ref, "^{commit}") + "\n")
		case ref == "HEAD" || ref == g.head:
			if g.commits == 0 {
				return exec.Deny(1, "")
			}
			return exec.Allow(sha(g.commits) + "\n")
		case strings.HasPrefix(ref, "refs/heads/"):
			if !g.branches[ref] {
				return exec.Deny(1, "")
			}
			return exec.Allow(sha(1) + "\n")
		}
		if g.pushed == "" {
			return exec.Deny(1, "")
		}
		return exec.Allow(g.pushed + "\n")
	case "push":
		if g.reject {
			return exec.Deny(1, " ! [rejected]        machine/laptop -> machine/laptop (fetch first)\nerror: failed to push some refs")
		}
		if g.remoteTip != "" {
			return exec.Deny(1, "error: failed to push some refs")
		}
		g.pushed = sha(g.commits)
	}
	return exec.Allow("")
}

// lockLog is a Mem that logs every lock taken and released: a store's by the
// store name, the central-root lock as "central", the publish lock as
// "publish", the attempt file of CheckPublish as "attempt". A lock named in busy is held by another writer: TryLock logs
// "busy <name>" and returns not ok, and Lock fails the call instead of
// waiting forever.
type lockLog struct {
	*vfs.Mem
	log  *[]string
	busy map[string]bool
}

func (l lockLog) lockName(path string) string {
	switch path {
	case filepath.Join("/home", centralLockName):
		return "central"
	case filepath.Join("/home", publishLockName):
		return "publish"
	case filepath.Join("/home", publishAttemptName):
		return "attempt"
	}
	return filepath.Base(filepath.Dir(path))
}

func (l lockLog) logged(name string, unlock func() error) func() error {
	*l.log = append(*l.log, "lock "+name)
	return func() error {
		*l.log = append(*l.log, "unlock "+name)
		return unlock()
	}
}

func (l lockLog) Lock(path string) (func() error, error) {
	name := l.lockName(path)
	if l.busy[name] {
		*l.log = append(*l.log, "wait on "+name)
		return nil, fmt.Errorf("blocking lock on %s, which another writer holds", name)
	}
	unlock, err := l.Mem.Lock(path)
	if err != nil {
		return nil, err
	}
	return l.logged(name, unlock), nil
}

func (l lockLog) TryLock(path string) (func() error, bool, error) {
	name := l.lockName(path)
	if l.busy[name] {
		*l.log = append(*l.log, "busy "+name)
		return nil, false, nil
	}
	unlock, ok, err := l.Mem.TryLock(path)
	if err != nil || !ok {
		return nil, ok, err
	}
	return l.logged(name, unlock), true, nil
}

func (l lockLog) TryLockDir(dir, name string) (func() error, bool, error) {
	return l.TryLock(filepath.Join(dir, name))
}

// publishFixture registers two central stores, out of name order, on a Mem
// whose machine is "laptop" by hostname, and returns the publish seams with a
// fakeGit over them. initialized makes the stores directory an initialized
// work tree publishing to /remote.git.
func publishFixture(t *testing.T, initialized bool) (lockLog, env.Fake, *exec.Fake, *fakeGit) {
	t.Helper()
	m := vfs.NewMem()
	e := env.Fake{Vars: map[string]string{"TASKMGR_HOME": "/home"}, Host: "laptop"}
	for _, name := range []string{"beta", "alpha"} {
		project := "/projects/" + name
		if err := m.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := initCentralWith(project, name, "", m, e, nil); err != nil {
			t.Fatalf("initCentralWith %s: %v", name, err)
		}
	}
	var log []string
	g := &fakeGit{m: m, log: &log}
	if initialized {
		if err := m.MkdirAll(filepath.Join(publishStores, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		g.remote, g.head, g.staged = "/remote.git", "refs/heads/machine/laptop", true
	}
	return lockLog{Mem: m, log: &log, busy: map[string]bool{}}, e, &exec.Fake{Func: g.run}, g
}

// subcommands returns each recorded call's git arguments after the fixed
// settings.
func subcommands(calls []exec.Spec) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, strings.Join(c.Argv[1+len(publishGitSettings):], " "))
	}
	return out
}

// loadPublish is a publisher with its configuration loaded, for a test that
// replaces its back-off or takes its publish lock itself.
func loadPublish(fs vfs.FS, e env.Environment, runner exec.Runner, opts ...Option) (*publisher, error) {
	p := newPublisher(fs, e, runner, opts)
	return p, p.load()
}

// holdPublishLock takes the publish lock as a publish with PID 4711, started
// at 14:02:00Z, would, and returns its release.
func holdPublishLock(t *testing.T, fs vfs.FS, e env.Fake) func() error {
	t.Helper()
	e.Pid = 4711
	at := time.Date(2026, 11, 13, 14, 2, 0, 0, time.UTC)
	holder, err := loadPublish(fs, e, nil, WithClock(func() time.Time { return at }))
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := holder.lockPublish()
	if err != nil {
		t.Fatalf("lockPublish: %v", err)
	}
	return unlock
}
