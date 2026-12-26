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

package tasks

// lifecycle_paths_test.go — L2 for the paths into and out of closed: Update,
// Close and Reopen on every combination of partition and stored status, with
// the hooks they fire, the records they log and the state they leave.

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

var (
	pathStored = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) // the times of the seeded issue
	pathStart  = time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC) // the clock of the operation under test
)

// pathStore is a store with one seeded issue and a hook on every close, reopen
// and update event.
type pathStore struct {
	*Store
	mem    *vfs.Mem
	runner *exec.Fake
	log    *bytes.Buffer
	id     string
}

func newPathStore(t *testing.T, inClosedDir bool, seed func(*Issue)) *pathStore {
	t.Helper()
	runner, log := &exec.Fake{}, &bytes.Buffer{}
	ticks := 0
	clock := func() time.Time {
		ticks++
		return pathStart.Add(time.Duration(ticks) * time.Second)
	}
	logger := slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s, m := newMemStore(t, withRunner(runner), WithClock(clock), WithLogger(logger))
	iss := &Issue{
		ID: "agt-path01", Title: "x", Status: StatusOpen, Type: TypeTask, Priority: PriorityDefault,
		Created: pathStored, Updated: pathStored,
	}
	seed(iss)
	data, err := Marshal(iss)
	if err != nil {
		t.Fatal(err)
	}
	path := s.filePath(iss.ID)
	if inClosedDir {
		path = s.closedFilePath(iss.ID)
	}
	if err := m.MkdirAll(s.closedDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteAtomic(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	p := &pathStore{Store: s, mem: m, runner: runner, log: log, id: iss.ID}
	hooks := &hookSet{}
	for _, trans := range []transition{transUpdate, transClose, transReopen} {
		for _, event := range []string{trans.preEvent(), trans.postEvent()} {
			hooks.hooks = append(hooks.hooks, compiledHook{id: event, event: event, run: []string{event}})
		}
	}
	s.hookBuilt, s.hookSet = true, hooks
	return p
}

func (p *pathStore) events() []string {
	events := []string{}
	for _, c := range p.runner.Calls() {
		events = append(events, envVal(c, "TASKMGR_HOOK_EVENT"))
	}
	return events
}

// writes lists the write and io_error records as "<msg>:<op>".
func (p *pathStore) writes(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, r := range records(t, p.log) {
		if r["msg"] == "write" || r["msg"] == "io_error" {
			out = append(out, fmt.Sprintf("%s:%s", r["msg"], r["op"]))
		}
	}
	return out
}

// state renders the stored issue. A time is "+n" for the nth reading of the
// clock by the operation, "stored" for the seeded one.
func (p *pathStore) state(t *testing.T) string {
	t.Helper()
	iss, err := p.Get(p.id)
	if err != nil {
		t.Fatal(err)
	}
	at := func(v time.Time) string {
		switch {
		case v.IsZero():
			return "none"
		case v.Equal(pathStored):
			return "stored"
		}
		return fmt.Sprintf("+%d", int(v.Sub(pathStart).Seconds()))
	}
	var dirs []string
	for _, f := range []struct{ dir, path string }{{"hot", p.filePath(p.id)}, {"closed/", p.closedFilePath(p.id)}} {
		if _, err := p.mem.Stat(f.path); err == nil {
			dirs = append(dirs, f.dir)
		}
	}
	return fmt.Sprintf("%s %q in %s, closed %s %q, updated %s",
		iss.Status, iss.Title, strings.Join(dirs, "+"), at(iss.Closed), iss.CloseReason, at(iss.Updated))
}

type pathOp func(s *Store, id string) (*MutationResult, error)

func updateOp(in UpdateInput) pathOp {
	return func(s *Store, id string) (*MutationResult, error) { return s.Update(id, in) }
}

var pathOps = map[string]pathOp{
	"Update title":             updateOp(UpdateInput{Title: ptr("new")}),
	"Update same title":        updateOp(UpdateInput{Title: ptr("x")}),
	"Update closed":            updateOp(UpdateInput{Status: ptr(StatusClosed)}),
	"Update closed, title":     updateOp(UpdateInput{Status: ptr(StatusClosed), Title: ptr("new")}),
	"Update open":              updateOp(UpdateInput{Status: ptr(StatusOpen)}),
	"Update in_progress,title": updateOp(UpdateInput{Status: ptr(StatusInProgress), Title: ptr("new")}),
	"Close":                    func(s *Store, id string) (*MutationResult, error) { return s.Close(id, "") },
	"Close with a reason":      func(s *Store, id string) (*MutationResult, error) { return s.Close(id, "why") },
	"Reopen":                   func(s *Store, id string) (*MutationResult, error) { return s.Reopen(id) },
}

func TestLifecyclePaths_EveryOperationOnEveryStoredState(t *testing.T) {
	stamped := func(iss *Issue) { iss.Closed, iss.CloseReason = pathStored, "old" }
	closed := func(iss *Issue) { iss.Status = StatusClosed; stamped(iss) }
	states := map[string]struct {
		inClosedDir bool
		seed        func(*Issue)
	}{
		"open":                          {false, func(*Issue) {}},
		"closed":                        {true, closed},
		"closed status in the hot dir":  {false, closed},
		"closed status without a time":  {false, func(iss *Issue) { iss.Status = StatusClosed }},
		"open status in the closed dir": {true, stamped},
		"open status with close fields": {false, stamped},
	}
	const immutable = "issue is closed and immutable: agt-path01"
	// <error> | <hook events> | <log records> | <stored issue>
	want := map[string]map[string]string{
		"open": {
			"Update title":             `| [pre-update post-update] | [write:update] | open "new" in hot, closed none "", updated +1`,
			"Update same title":        `| [] | [] | open "x" in hot, closed none "", updated stored`,
			"Update open":              `| [] | [] | open "x" in hot, closed none "", updated stored`,
			"Update in_progress,title": `| [pre-update post-update] | [write:update] | in_progress "new" in hot, closed none "", updated +1`,
			"Update closed":            `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "", updated +1`,
			"Update closed, title":     `| [pre-close post-close] | [write:close] | closed "new" in closed/, closed +1 "", updated +1`,
			"Close":                    `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "", updated +2`,
			"Close with a reason":      `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "why", updated +2`,
			"Reopen":                   `| [] | [] | open "x" in hot, closed none "", updated stored`,
		},
		"closed": {
			"Update title":             immutable + ` | [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Update same title":        immutable + ` | [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Update open":              `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
			"Update in_progress,title": `| [pre-reopen post-reopen] | [write:reopen] | in_progress "new" in hot, closed none "", updated +1`,
			"Update closed":            immutable + ` | [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Update closed, title":     immutable + ` | [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Close":                    `| [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Close with a reason":      `| [] | [] | closed "x" in closed/, closed stored "old", updated stored`,
			"Reopen":                   `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
		},
		"closed status in the hot dir": {
			"Update title":             immutable + ` | [] | [] | closed "x" in hot, closed stored "old", updated stored`,
			"Update same title":        immutable + ` | [] | [] | closed "x" in hot, closed stored "old", updated stored`,
			"Update open":              `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
			"Update in_progress,title": `| [pre-reopen post-reopen] | [write:reopen] | in_progress "new" in hot, closed none "", updated +1`,
			"Update closed":            immutable + ` | [] | [] | closed "x" in hot, closed stored "old", updated stored`,
			"Update closed, title":     immutable + ` | [] | [] | closed "x" in hot, closed stored "old", updated stored`,
			"Close":                    `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed stored "old", updated +1`,
			"Close with a reason":      `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed stored "why", updated +1`,
			"Reopen":                   `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
		},
		"closed status without a time": {
			"Update title":             immutable + ` | [] | [] | closed "x" in hot, closed none "", updated stored`,
			"Update same title":        immutable + ` | [] | [] | closed "x" in hot, closed none "", updated stored`,
			"Update open":              `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
			"Update in_progress,title": `| [pre-reopen post-reopen] | [write:reopen] | in_progress "new" in hot, closed none "", updated +1`,
			"Update closed":            immutable + ` | [] | [] | closed "x" in hot, closed none "", updated stored`,
			"Update closed, title":     immutable + ` | [] | [] | closed "x" in hot, closed none "", updated stored`,
			"Close":                    `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "", updated +2`,
			"Close with a reason":      `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "why", updated +2`,
			"Reopen":                   `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
		},
		"open status in the closed dir": {
			"Update title":             immutable + ` | [pre-update] | [io_error:update] | open "x" in closed/, closed stored "old", updated stored`,
			"Update same title":        `| [] | [] | open "x" in closed/, closed stored "old", updated stored`,
			"Update open":              `| [] | [] | open "x" in closed/, closed stored "old", updated stored`,
			"Update in_progress,title": immutable + ` | [pre-update] | [io_error:update] | open "x" in closed/, closed stored "old", updated stored`,
			"Update closed":            `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "old", updated +1`,
			"Update closed, title":     `| [pre-close post-close] | [write:close] | closed "new" in closed/, closed +1 "old", updated +1`,
			"Close":                    `| [] | [] | open "x" in closed/, closed stored "old", updated stored`,
			"Close with a reason":      `| [] | [] | open "x" in closed/, closed stored "old", updated stored`,
			"Reopen":                   `| [pre-reopen post-reopen] | [write:reopen] | open "x" in hot, closed none "", updated +1`,
		},
		"open status with close fields": {
			"Update title":             `| [pre-update post-update] | [write:update] | open "new" in hot, closed stored "old", updated +1`,
			"Update same title":        `| [] | [] | open "x" in hot, closed stored "old", updated stored`,
			"Update open":              `| [] | [] | open "x" in hot, closed stored "old", updated stored`,
			"Update in_progress,title": `| [pre-update post-update] | [write:update] | in_progress "new" in hot, closed stored "old", updated +1`,
			"Update closed":            `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "old", updated +1`,
			"Update closed, title":     `| [pre-close post-close] | [write:close] | closed "new" in closed/, closed +1 "old", updated +1`,
			"Close":                    `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "old", updated +2`,
			"Close with a reason":      `| [pre-close post-close] | [write:close] | closed "x" in closed/, closed +1 "why", updated +2`,
			"Reopen":                   `| [] | [] | open "x" in hot, closed stored "old", updated stored`,
		},
	}
	for stateName, state := range states {
		for opName, op := range pathOps {
			t.Run(stateName+"/"+opName, func(t *testing.T) {
				p := newPathStore(t, state.inClosedDir, state.seed)
				before, err := p.Get(p.id)
				if err != nil {
					t.Fatal(err)
				}
				res, err := op(p.Store, p.id)
				errText := ""
				if err != nil {
					errText = err.Error() + " "
				}
				got := fmt.Sprintf("%s| %v | %v | %s", errText, p.events(), p.writes(t), p.state(t))
				if want := want[stateName][opName]; got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
				if err != nil {
					if res != nil {
						t.Errorf("result = %+v beside an error, want nil", res)
					}
					return
				}
				if after, err := p.Get(p.id); err != nil || !reflect.DeepEqual(toHookIssue(res.Issue), toHookIssue(after)) {
					t.Errorf("returned %+v, stored %+v (%v)", res.Issue, after, err)
				}
				for _, c := range p.runner.Calls() {
					wantPayload, err := buildHookPayload(envVal(c, "TASKMGR_HOOK_EVENT"), before, res.Issue)
					if err != nil {
						t.Fatal(err)
					}
					if string(c.Stdin) != string(wantPayload) {
						t.Errorf("payload = %s\nwant      %s", c.Stdin, wantPayload)
					}
				}
			})
		}
	}
}

// gatedPaths are the five ways to a gated write, each with the state it starts
// from and the transition it is.
var gatedPaths = map[string]struct {
	closed bool
	op     string
	trans  transition
}{
	"update":                {false, "Update title", transUpdate},
	"close":                 {false, "Close", transClose},
	"close through update":  {false, "Update closed", transClose},
	"reopen":                {true, "Reopen", transReopen},
	"reopen through update": {true, "Update open", transReopen},
}

func seedClosed(closed bool) func(*Issue) {
	return func(iss *Issue) {
		if closed {
			iss.Status, iss.Closed, iss.CloseReason = StatusClosed, pathStored, "old"
		}
	}
}

func TestLifecyclePaths_PreHookDenies_NothingIsWrittenOrLogged(t *testing.T) {
	for name, path := range gatedPaths {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, path.closed, seedClosed(path.closed))
			before := p.state(t)
			p.runner.Func = func(exec.Spec) exec.Result { return exec.Deny(1, "no") }
			var denied *HookDeniedError
			if _, err := pathOps[path.op](p.Store, p.id); !errors.As(err, &denied) || denied.Event != path.trans.preEvent() {
				t.Fatalf("err = %v, want a denial by %s", err, path.trans.preEvent())
			}
			if got := p.state(t); got != before {
				t.Errorf("state = %s, want %s", got, before)
			}
			if got := p.events(); !reflect.DeepEqual(got, []string{path.trans.preEvent()}) {
				t.Errorf("events = %v, want the pre-hook alone", got)
			}
			if got := p.writes(t); len(got) != 0 {
				t.Errorf("records = %v, want none", got)
			}
		})
	}
}

func TestLifecyclePaths_WriteFails_LogsTheTransitionAndRunsNoPostHook(t *testing.T) {
	for name, path := range gatedPaths {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, path.closed, seedClosed(path.closed))
			before := p.state(t)
			boom := errors.New("disk full")
			target := p.filePath(p.id)
			if path.trans == transClose {
				target = p.closedFilePath(p.id)
			}
			p.mem.FailOn("WriteAtomic", target, boom)
			if _, err := pathOps[path.op](p.Store, p.id); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want the write failure", err)
			}
			if got := p.state(t); got != before {
				t.Errorf("state = %s, want %s", got, before)
			}
			if got := p.events(); !reflect.DeepEqual(got, []string{path.trans.preEvent()}) {
				t.Errorf("events = %v, want the pre-hook alone", got)
			}
			if got, want := p.writes(t), []string{"io_error:" + string(path.trans)}; !reflect.DeepEqual(got, want) {
				t.Errorf("records = %v, want %v", got, want)
			}
		})
	}
}

func TestLifecyclePaths_HooksAnswer_HintsAndWarningsReachTheResult(t *testing.T) {
	for name, path := range gatedPaths {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, path.closed, seedClosed(path.closed))
			p.runner.Func = func(c exec.Spec) exec.Result { return exec.Allow(envVal(c, "TASKMGR_HOOK_EVENT")) }
			res, err := pathOps[path.op](p.Store, p.id)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{path.trans.preEvent(), path.trans.postEvent()}; !reflect.DeepEqual(res.Hints, want) {
				t.Errorf("hints = %v, want %v", res.Hints, want)
			}

			p = newPathStore(t, path.closed, seedClosed(path.closed))
			p.runner.Func = func(c exec.Spec) exec.Result {
				if isPostEvent(envVal(c, "TASKMGR_HOOK_EVENT")) {
					return exec.Deny(1, "late")
				}
				return exec.Allow("")
			}
			if res, err := pathOps[path.op](p.Store, p.id); err != nil || len(res.Warnings) != 1 {
				t.Errorf("a failed post-hook gave %+v, %v; want one warning", res, err)
			}
		})
	}
}

// Update checks the whole issue and its references, Close checks the fields, and
// Reopen checks only for a dependency cycle.
func TestLifecyclePaths_ChecksBeforeTheHooks(t *testing.T) {
	const gone = "agt-gone00"
	cases := map[string]struct {
		closed  bool
		seed    func(*Issue)
		op      pathOp
		field   string // of the refusal; "" when the operation succeeds
		message string
	}{
		"Update: a dangling reference":                       {false, nil, updateOp(UpdateInput{Parent: ptr(gone)}), "parent", "does not exist"},
		"Update: an unknown status":                          {false, nil, updateOp(UpdateInput{Status: ptr(Status("bogus"))}), "status", "unknown status"},
		"Update: an empty status":                            {false, nil, updateOp(UpdateInput{Status: ptr(Status(""))}), "status", "unknown status"},
		"Update closed: a new dangling reference":            {false, nil, updateOp(UpdateInput{Status: ptr(StatusClosed), Parent: ptr(gone)}), "parent", "does not exist"},
		"Update closed: a field before a reference":          {false, nil, updateOp(UpdateInput{Status: ptr(StatusClosed), Parent: ptr(gone), Title: ptr("")}), "title", "empty"},
		"Update closed: a stored dangling reference":         {false, func(iss *Issue) { iss.BlockedBy = []string{gone} }, pathOps["Update closed"], "", ""},
		"Update open on closed: an unknown status":           {true, nil, updateOp(UpdateInput{Status: ptr(Status("bogus"))}), "status", "unknown status"},
		"Update open on closed: a stored dangling reference": {true, func(iss *Issue) { iss.BlockedBy = []string{gone} }, pathOps["Update open"], "blocked_by", "does not exist"},
		"Close: a stored dangling reference":                 {false, func(iss *Issue) { iss.BlockedBy = []string{gone} }, pathOps["Close"], "", ""},
		"Reopen: a stored dangling reference":                {true, func(iss *Issue) { iss.BlockedBy = []string{gone} }, pathOps["Reopen"], "", ""},
		"Reopen: a stored self-edge":                         {true, func(iss *Issue) { iss.BlockedBy = []string{iss.ID} }, pathOps["Reopen"], "", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, c.closed, func(iss *Issue) {
				seedClosed(c.closed)(iss)
				if c.seed != nil {
					c.seed(iss)
				}
			})
			before := p.state(t)
			_, err := c.op(p.Store, p.id)
			if c.field == "" {
				if err != nil {
					t.Fatalf("err = %v, want success", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != c.field || !strings.Contains(ve.Message, c.message) {
				t.Fatalf("err = %v, want %s: %s", err, c.field, c.message)
			}
			if got := p.events(); len(got) != 0 {
				t.Errorf("events = %v, want none for a change the engine refuses", got)
			}
			if got := p.writes(t); len(got) != 0 {
				t.Errorf("records = %v, want none", got)
			}
			if got := p.state(t); got != before {
				t.Errorf("state = %s, want %s", got, before)
			}
		})
	}
}

func TestLifecyclePaths_UnreadableNeighbour_StopsOnlyUpdate(t *testing.T) {
	for name, path := range gatedPaths {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, path.closed, seedClosed(path.closed))
			if err := p.mem.WriteAtomic(p.filePath("agt-broken"), []byte("no frontmatter"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := pathOps[path.op](p.Store, p.id)
			if viaUpdate := strings.HasPrefix(path.op, "Update"); (err != nil) != viaUpdate {
				t.Errorf("err = %v, want an error only through Update", err)
			}
		})
	}
}

func TestLifecyclePaths_MalformedHooks_AreReportedBeforeAnUnknownID(t *testing.T) {
	p := newPathStore(t, false, func(*Issue) {})
	bad := errors.New("malformed hooks")
	p.hookSet, p.hookErr = nil, bad
	for name, op := range pathOps {
		if _, err := op(p.Store, "agt-absent"); !errors.Is(err, bad) {
			t.Errorf("%s = %v, want the hooks error", name, err)
		}
	}
}

// TestUpdate_ReopenIntoADependencyCycle_IsRefused is the same rule for Update.
func TestReopen_IntoADependencyCycle_IsRefusedUntilAnOpenIssueDropsItsEdge(t *testing.T) {
	s, m := newMemStore(t)
	b := mustCreate(t, s, CreateInput{Title: "b"})
	a := mustCreate(t, s, CreateInput{Title: "a", BlockedBy: []string{b.ID}})
	if _, err := s.Close(a.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDep(b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	before := filesUnder(t, m, s.dir)

	_, err := s.Reopen(a.ID)
	wantRefusal(t, err, "blocked_by", "dependency cycle: "+a.ID+" -> "+b.ID+" -> "+a.ID+
		"; this issue is closed, so remove another step of it with 'taskmgr dep rm'")
	assertFiles(t, s, before)

	if err := s.RemoveDep(b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reopen(a.ID); err != nil {
		t.Errorf("Reopen without the cycle = %v, want it accepted", err)
	}
}

func TestReopen_UnreadableIssue_StopsItOnlyAsABlocker(t *testing.T) {
	const broken = "agt-broken"
	for name, c := range map[string]struct {
		blockedBy func(id string) string
		refused   bool
	}{
		"the blocker":                {func(string) string { return broken }, true},
		"unrelated, blocker is gone": {func(string) string { return "agt-gone00" }, false},
		"unrelated, self-edge":       {func(id string) string { return id }, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPathStore(t, true, func(iss *Issue) {
				seedClosed(true)(iss)
				iss.BlockedBy = []string{c.blockedBy(iss.ID)}
			})
			if err := p.mem.WriteAtomic(p.filePath(broken), []byte("no frontmatter"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := p.Reopen(p.id)
			if (err != nil) != c.refused {
				t.Errorf("Reopen = %v, want refused %v", err, c.refused)
			}
			if got := p.events(); c.refused && len(got) != 0 {
				t.Errorf("events = %v, want none for a change the engine refuses", got)
			}
		})
	}
}

func TestReopen_UnreadableClosedBlocker_IsNotRead(t *testing.T) {
	p := newPathStore(t, true, func(iss *Issue) {
		seedClosed(true)(iss)
		iss.BlockedBy = []string{"agt-broken"}
	})
	if err := p.mem.WriteAtomic(p.closedFilePath("agt-broken"), []byte("no frontmatter"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Reopen(p.id); err != nil {
		t.Errorf("Reopen = %v, want it accepted: a closed blocker ends the walk", err)
	}
}
