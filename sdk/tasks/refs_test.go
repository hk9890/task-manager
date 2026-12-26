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

// refs_test.go — L1 tests for the reference and edge rules in refs.go.

import (
	"errors"
	"slices"
	"testing"
)

func openIssue(id string, edit func(*Issue)) *Issue {
	iss := &Issue{ID: id, Title: "t", Status: StatusOpen, Type: TypeTask}
	if edit != nil {
		edit(iss)
	}
	return iss
}

func indexOf(issues ...*Issue) map[string]*Issue {
	idx := make(map[string]*Issue, len(issues))
	for _, iss := range issues {
		idx[iss.ID] = iss
	}
	return idx
}

func notStored(string) (*Issue, error) { return nil, ErrNotFound }

func storedAs(iss *Issue) storedIssue {
	return func(string) (*Issue, error) { return iss, nil }
}

func wantRefusal(t *testing.T, err error, field, message string) {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v, want a *ValidationError on %q", err, field)
	}
	if ve.Field != field || ve.Message != message {
		t.Errorf("got %q: %q, want %q: %q", ve.Field, ve.Message, field, message)
	}
}

func TestCheckRefs_NewIssue(t *testing.T) {
	cases := []struct {
		name           string
		edit           func(*Issue)
		field, message string // empty when the issue is accepted
	}{
		{name: "no edges"},
		{name: "open targets", edit: func(i *Issue) {
			i.Parent, i.BlockedBy, i.Related = "agt-open", []string{"agt-open"}, []string{"agt-open"}
		}},
		{name: "targets in closed/", edit: func(i *Issue) {
			i.Parent, i.BlockedBy, i.Related = "agt-closed", []string{"agt-closed"}, []string{"agt-closed"}
		}},
		{name: "mutual related", edit: func(i *Issue) { i.Related = []string{"agt-relates"} }},
		{
			name: "dangling parent", edit: func(i *Issue) { i.Parent = "agt-gone" },
			field: "parent", message: `referenced issue "agt-gone" does not exist`,
		},
		{
			name: "dangling blocker", edit: func(i *Issue) { i.BlockedBy = []string{"agt-open", "agt-gone"} },
			field: "blocked_by", message: `referenced issue "agt-gone" does not exist`,
		},
		{
			name: "dangling related", edit: func(i *Issue) { i.Related = []string{"agt-closed", "agt-gone"} },
			field: "related", message: `referenced issue "agt-gone" does not exist`,
		},
		{
			name: "dependency cycle", edit: func(i *Issue) { i.BlockedBy = []string{"agt-waits"} },
			field: "blocked_by", message: "dependency cycle: agt-new -> agt-waits -> agt-new",
		},
		{
			name: "parent cycle", edit: func(i *Issue) { i.Parent = "agt-child" },
			field: "parent", message: "parent cycle: agt-new -> agt-child -> agt-new",
		},
		{
			name:  "parent is reported before blocked_by",
			edit:  func(i *Issue) { i.Parent, i.BlockedBy = "agt-gone1", []string{"agt-gone2"} },
			field: "parent", message: `referenced issue "agt-gone1" does not exist`,
		},
		{
			name:  "a dangling related is reported before a cycle",
			edit:  func(i *Issue) { i.BlockedBy, i.Related = []string{"agt-waits"}, []string{"agt-gone"} },
			field: "related", message: `referenced issue "agt-gone" does not exist`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iss := openIssue("agt-new", c.edit)
			idx := indexOf(iss,
				openIssue("agt-open", nil),
				openIssue("agt-waits", func(i *Issue) { i.BlockedBy = []string{"agt-new"} }),
				openIssue("agt-child", func(i *Issue) { i.Parent = "agt-new" }),
				openIssue("agt-relates", func(i *Issue) { i.Related = []string{"agt-new"} }),
			)
			err := checkRefs(iss, idx, closedSet("agt-closed"), notStored)
			if c.field == "" {
				if err != nil {
					t.Errorf("got %v, want the issue accepted", err)
				}
				return
			}
			wantRefusal(t, err, c.field, c.message)
		})
	}
}

func TestCheckRefs_StoredFault_IsRefusedOnlyWhenTheWriteIntroducesIt(t *testing.T) {
	stored := openIssue("agt-1", func(i *Issue) {
		i.Parent = "agt-gone1"
		i.BlockedBy = []string{"agt-gone2", "agt-waits"}
		i.Related = []string{"agt-gone3"}
	})
	cases := []struct {
		name           string
		edit           func(*Issue)
		field, message string // empty when the write is accepted
	}{
		{name: "another field changes", edit: func(i *Issue) { i.Title = "other" }},
		{name: "a blocker is removed", edit: func(i *Issue) { i.BlockedBy = []string{"agt-waits"} }},
		{
			name: "a valid value joins a list with a fault", edit: func(i *Issue) { i.BlockedBy = append(i.BlockedBy, "agt-open") },
			field: "blocked_by", message: `referenced issue "agt-gone2" does not exist`,
		},
		{
			name: "a new fault behind stored ones", edit: func(i *Issue) { i.Related = []string{"agt-gone4"} },
			field: "related", message: `referenced issue "agt-gone4" does not exist`,
		},
		{
			name: "a change of partition", edit: func(i *Issue) { i.Status = StatusClosed },
			field: "parent", message: `referenced issue "agt-gone1" does not exist`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := cloneIssue(stored)
			c.edit(next)
			idx := indexOf(next,
				openIssue("agt-open", nil),
				openIssue("agt-waits", func(i *Issue) { i.BlockedBy = []string{"agt-1"} }),
			)
			err := checkRefs(next, idx, closedSet(), storedAs(stored))
			if c.field == "" {
				if err != nil {
					t.Errorf("got %v, want the write accepted", err)
				}
				return
			}
			wantRefusal(t, err, c.field, c.message)
		})
	}
}

func TestCheckRefs_LookupError_IsReturned(t *testing.T) {
	unreadable := errors.New("closed/ is unreadable")
	failing := func(string) (bool, error) { return false, unreadable }
	for field, edit := range map[string]func(*Issue){
		"parent":     func(i *Issue) { i.Parent = "agt-2" },
		"blocked_by": func(i *Issue) { i.BlockedBy = []string{"agt-2"} },
		"related":    func(i *Issue) { i.Related = []string{"agt-2"} },
	} {
		iss := openIssue("agt-1", edit)
		if err := checkRefs(iss, indexOf(iss), failing, notStored); !errors.Is(err, unreadable) {
			t.Errorf("%s: got %v, want the lookup error", field, err)
		}
	}
}

// Both lookups are file reads under the store lock.
func TestCheckRefs_LooksUpOnlyWhatItNeeds(t *testing.T) {
	iss := openIssue("agt-1", func(i *Issue) {
		i.Parent = "agt-open"
		i.BlockedBy = []string{"agt-open", "agt-closed"}
	})
	var looked []string
	isInClosed := func(id string) (bool, error) {
		looked = append(looked, id)
		return true, nil
	}
	stored := func(string) (*Issue, error) {
		t.Error("the stored issue was read, but there is no violation")
		return nil, ErrNotFound
	}
	if err := checkRefs(iss, indexOf(iss, openIssue("agt-open", nil)), isInClosed, stored); err != nil {
		t.Fatal(err)
	}
	if want := []string{"agt-closed"}; !slices.Equal(looked, want) {
		t.Errorf("looked up %v in closed/, want %v", looked, want)
	}
}

func TestStoredEdgeFault_RewordsOnlyAFaultInTheStoredList(t *testing.T) {
	const selfMsg = "issue cannot block itself"
	notAnIssue := errors.New("disk full")
	cases := []struct {
		name      string
		blockedBy []string
		err       error
		want      string // empty when err is returned unchanged
	}{
		{name: "not a violation", err: notAnIssue},
		{name: "another field", err: dangling("related", "agt-gone")},
		{name: "the added value dangles", err: dangling("blocked_by", "agt-new")},
		{name: "a cycle the add closes", err: invalid("blocked_by", "dependency cycle: agt-1 -> agt-new -> agt-1")},
		{
			name: "a stored value dangles", blockedBy: []string{"agt-gone"}, err: dangling("blocked_by", "agt-gone"),
			want: `stored value "agt-gone" references an issue that does not exist; remove it with 'taskmgr dep rm'`,
		},
		{
			name: "a stored value is no ID", blockedBy: []string{"../x"}, err: dangling("blocked_by", "../x"),
			want: `stored value "../x" is not a valid issue ID; remove it with 'taskmgr dep rm'`,
		},
		{
			name: "a stored self-edge", blockedBy: []string{"agt-1"}, err: invalid("blocked_by", selfMsg),
			want: `stored value "agt-1" names the issue itself; remove it with 'taskmgr dep rm'`,
		},
		{
			name: "a stored duplicate", blockedBy: []string{"agt-2", "agt-2"}, err: invalid("blocked_by", `duplicate dependency "agt-2"`),
			want: `stored duplicate dependency "agt-2"; remove it with 'taskmgr dep rm'`,
		},
		{
			name: "a stored cycle", blockedBy: []string{"agt-waits"}, err: invalid("blocked_by", "dependency cycle: agt-1 -> agt-waits -> agt-1"),
			want: "stored dependency cycle: agt-1 -> agt-waits -> agt-1; remove it with 'taskmgr dep rm'",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iss := openIssue("agt-1", func(i *Issue) { i.BlockedBy = c.blockedBy })
			idx := indexOf(iss, openIssue("agt-waits", func(i *Issue) { i.BlockedBy = []string{"agt-1"} }))
			got := storedEdgeFault(c.err, iss, idx, "agt-new", "blocked_by", selfMsg, "dep rm")
			if c.want == "" {
				if got != c.err {
					t.Errorf("got %v, want %v unchanged", got, c.err)
				}
				return
			}
			wantRefusal(t, got, "blocked_by", c.want)
		})
	}
}

func TestReopenCycle_IsALiveCycleThroughAnotherIssue(t *testing.T) {
	const hint = "; this issue is closed, so remove another step of it with 'taskmgr dep rm'"
	blockedBy := func(ids ...string) func(*Issue) { return func(i *Issue) { i.BlockedBy = ids } }
	hot := indexOf(
		openIssue("agt-free", nil),
		openIssue("agt-waits", blockedBy("agt-1")),
		openIssue("agt-far", blockedBy("agt-free", "agt-waits")),
		openIssue("agt-loop1", blockedBy("agt-loop2")),
		openIssue("agt-loop2", blockedBy("agt-loop1")),
		openIssue("agt-done", func(i *Issue) {
			i.Status = StatusClosed
			i.BlockedBy = []string{"agt-1"}
		}),
	)
	unreadable := errors.New("closed: permission denied")
	open := func(id string) (*Issue, error) {
		if id == "agt-unreadable" {
			return nil, unreadable
		}
		if iss := hot[id]; iss != nil {
			return iss, nil
		}
		return nil, errNotFound(id)
	}
	cases := []struct {
		name      string
		blockedBy []string
		want      string // empty when the reopen closes no cycle
	}{
		{name: "no blocker"},
		{name: "a blocker that does not lead back", blockedBy: []string{"agt-free"}},
		{name: "a blocker outside the hot directory", blockedBy: []string{"agt-gone"}},
		{name: "a blocker on a cycle of others", blockedBy: []string{"agt-loop1"}},
		{name: "a blocker with a closed status leads back", blockedBy: []string{"agt-done"}},
		{name: "only itself", blockedBy: []string{"agt-1"}},
		{name: "a blocker leads back", blockedBy: []string{"agt-waits"}, want: "dependency cycle: agt-1 -> agt-waits -> agt-1" + hint},
		{name: "a chain leads back", blockedBy: []string{"agt-far"}, want: "dependency cycle: agt-1 -> agt-far -> agt-waits -> agt-1" + hint},
		{name: "itself and a blocker that leads back", blockedBy: []string{"agt-1", "agt-waits"}, want: "dependency cycle: agt-1 -> agt-waits -> agt-1" + hint},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := reopenCycle(openIssue("agt-1", blockedBy(c.blockedBy...)), open)
			if c.want != "" {
				wantRefusal(t, err, "blocked_by", c.want)
			} else if err != nil {
				t.Errorf("got %v, want no cycle", err)
			}
		})
	}
	if err := reopenCycle(openIssue("agt-1", blockedBy("agt-unreadable")), open); !errors.Is(err, unreadable) {
		t.Errorf("got %v, want the lookup error", err)
	}
}

func TestDropEdge_RemovesEveryOccurrenceAndReportsAChange(t *testing.T) {
	cases := []struct {
		name     string
		in, want []string
		changed  bool
	}{
		{"absent", []string{"a", "b"}, []string{"a", "b"}, false},
		{"empty list", nil, nil, false},
		{"repeated", []string{"x", "a", "x", "b"}, []string{"a", "b"}, true},
	}
	for _, c := range cases {
		list := slices.Clone(c.in)
		if got := dropEdge(&list, "x"); got != c.changed || !slices.Equal(list, c.want) {
			t.Errorf("%s: dropEdge = %v with %v, want %v with %v", c.name, got, list, c.changed, c.want)
		}
	}
}
