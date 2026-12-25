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

// ready.go — the pure graph rules behind ready/blocked/list.
//
// Everything here is a plain function over values: an in-memory index of issues
// and a caller-supplied predicate for "is this ID closed?". Nothing in this file
// touches the filesystem, directly or through a *Store, which is what lets the
// rules be unit-tested at L1 with no store at all. The methods that fetch the
// index and answer that predicate live in store.go, the imperative shell.
//
// The boundary is enforced by TestImportBoundary_PureCoreNoSeams, which fails a
// pure-core file that imports any of the three seams OR declares a method on
// *Store — a method reaches the seam through s.fs, which no import list reveals.

package tasks

import (
	"fmt"
	"sort"
	"strings"
)

// closedStat reports whether the closed/ partition holds the issue id.
type closedStat func(id string) (bool, error)

// openBlockers returns the IDs of an issue's blockers that are not yet closed.
//
// A blocker present in the hot index (idx) is open if its status is not closed.
// A blocker absent from the hot index is checked against the closed/ partition
// via a cheap vfs.Stat: if found there it is resolved (closed); if found in
// neither partition it is dangling — treated as unresolved to surface the
// inconsistency (dangling refs are rejected at write time by checkRefsWith and
// should not arise during ordinary ready/blocked computation). This satisfies
// TASK-STORAGE-SPEC §9: "A blocker that exists in closed/ counts as resolved."
func openBlockers(idx map[string]*Issue, isInClosed closedStat, iss *Issue) ([]string, error) {
	var open []string
	for _, b := range iss.BlockedBy {
		blk, ok := idx[b]
		if !ok {
			closed, err := isInClosed(b)
			if err != nil {
				return nil, err
			}
			if !closed {
				// Dangling: not in hot, not in closed. Per spec this should have
				// been caught at write time; treat as unresolved to surface the
				// inconsistency rather than silently marking the issue as ready.
				open = append(open, b)
			}
			// Found in closed/ → resolved; skip.
			continue
		}
		if !blk.Status.IsClosed() {
			open = append(open, b)
		}
	}
	return open, nil
}

// isReady reports whether iss is available to work on: open work with no open
// blocker. isBlocked reports the opposite face of the same rule: non-closed
// work that something open is holding back.
//
// These two are the single definition of the classification. Two public
// surfaces ask the question — Store.Ready/Store.Blocked and the query engine's
// `ready`/`blocked` predicates (QUERY-SPEC §4) — and they must agree, because
// `taskmgr ready` and `taskmgr list -q ready` are the same question through
// different front ends. They were written out twice, in two files and two
// expressions, so a change to the rule could land in one and not the other with
// nothing to catch it.
//
// Documents (type doc) are not work and are excluded from both
// (TASK-STORAGE-SPEC §9). open is the result of openBlockers for iss.
func isReady(iss *Issue, open []string) bool {
	return iss.Type.IsWork() && iss.Status == StatusOpen && len(open) == 0
}

func isBlocked(iss *Issue, open []string) bool {
	return iss.Type.IsWork() && !iss.Status.IsClosed() && len(open) > 0
}

// BlockedIssue pairs a blocked issue with the open blockers holding it back.
type BlockedIssue struct {
	Issue     *Issue
	BlockedBy []Ref
}

// GraphNode is an issue of the hot set with its place in the dependency graph.
// BlockedBy holds the open blockers of a blocked issue.
type GraphNode struct {
	Issue     *Issue
	Ready     bool
	Blocked   bool
	BlockedBy []Ref
}

// findParentCycle returns the parent chain that leads from start back to start,
// or "" when start is not among its own ancestors.
func findParentCycle(idx map[string]*Issue, start string) string {
	path := []string{start}
	seen := map[string]bool{start: true}
	for id := idx[start].Parent; id != ""; id = idx[id].Parent {
		path = append(path, id)
		if id == start {
			return strings.Join(path, " -> ")
		}
		if _, ok := idx[id]; !ok || seen[id] {
			return ""
		}
		seen[id] = true
	}
	return ""
}

// findCycle returns the path of BlockedBy edges that leads from start back to
// start, or "" when there is none. A cycle that start only leads to is not
// start's: it was there before, and must not refuse a new edge to it.
//
// The depth-first search keeps its own stack, because a deep dependency chain
// would overflow a recursive one. The search visits each issue once: when the
// first visit found no way back to start, a second finds none either.
func findCycle(idx map[string]*Issue, start string) string {
	if _, ok := idx[start]; !ok {
		return ""
	}
	type frame struct {
		id   string
		next int // index into idx[id].BlockedBy of the next edge to follow
	}
	stack := []frame{{id: start}}
	seen := map[string]bool{start: true}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next == len(idx[top.id].BlockedBy) {
			stack = stack[:len(stack)-1]
			continue
		}
		b := idx[top.id].BlockedBy[top.next]
		top.next++
		if b == start {
			path := make([]string, 0, len(stack)+1)
			for _, f := range stack {
				path = append(path, f.id)
			}
			return strings.Join(append(path, start), " -> ")
		}
		if _, ok := idx[b]; ok && !seen[b] {
			seen[b] = true
			stack = append(stack, frame{id: b})
		}
	}
	return ""
}

// Filter selects and orders issues for List.
//
// Scope semantics (TASK-STORAGE-SPEC §5, SDK-SPEC §4, QUERY-SPEC.md §5):
//   - By default only the hot (active) set is scanned. Closed issues in
//     closed/ are never read unless explicitly requested.
//   - Set IncludeClosed:true to read both hot and cold partitions.
//   - Set Expr to a filter expression (QUERY-SPEC.md); if the expression
//     references closed work (status == "closed", or a closed field comparison),
//     the cold partition is included automatically — IncludeClosed need not be
//     set explicitly in that case.
type Filter struct {
	Expr          string    // filter expression (QUERY-SPEC.md); closed-scope auto-detected
	IncludeClosed bool      // when true, read closed/ in addition to the hot set
	Sort          SortField // presentation order
	Reverse       bool      // reverse the sort order
	Offset        int       // matches to skip after sort/reverse, before Limit (0 = none); negatives clamp to 0
	Limit         int       // 0 = no limit; negatives clamp to 0
}

// Page is a windowed List result plus the total number of matches in scope
// (before Offset/Limit) — the value a paging viewer needs to size a scrollbar.
//
// The window and the total come from one directory snapshot (SDK-SPEC §4).
// Paging is NOT isolated across calls: a store mutated between page fetches can
// skip or repeat an item at a window boundary.
type Page struct {
	Issues []*Issue // the window: matches[Offset : Offset+Limit] (matches[Offset:] when Limit==0)
	Total  int      // total matches in scope, before Offset/Limit
}

// SortField names the orderings List understands.
type SortField string

const (
	SortWork     SortField = "" // priority then created (default)
	SortID       SortField = "id"
	SortPriority SortField = "priority"
	SortCreated  SortField = "created"
	SortUpdated  SortField = "updated"
	SortClosed   SortField = "closed"
)

// ParseSortField reads an ordering by the name the CLI's --sort and a query
// link's sort parameter take: "work" and "" are SortWork, and the other names
// are the SortField values.
func ParseSortField(name string) (SortField, error) {
	switch f := SortField(name); f {
	case "work":
		return SortWork, nil
	case SortWork, SortID, SortPriority, SortCreated, SortUpdated, SortClosed:
		return f, nil
	}
	return "", fmt.Errorf("unknown sort field %q: want work, id, priority, created, updated or closed", name)
}

// window applies the offset/limit paging rules shared by List and ListPage:
// negative offset/limit clamp to 0, an offset past the end yields nil, and a
// positive limit caps the returned slice.
func window(matches []*Issue, offset, limit int) []*Issue {
	if offset < 0 {
		offset = 0
	}
	if limit < 0 {
		limit = 0
	}
	if offset >= len(matches) {
		return nil
	}
	matches = matches[offset:]
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches
}

func sortIssues(issues []*Issue, field SortField) {
	switch field {
	case SortID:
		sort.Slice(issues, func(i, j int) bool { return issues[i].ID < issues[j].ID })
	case SortPriority:
		sort.Slice(issues, func(i, j int) bool { return less(issues[i], issues[j]) })
	case SortCreated:
		sort.Slice(issues, func(i, j int) bool {
			a, b := issues[i], issues[j]
			if !a.Created.Equal(b.Created) {
				return a.Created.After(b.Created)
			}
			return a.ID < b.ID
		})
	case SortUpdated:
		sort.Slice(issues, func(i, j int) bool {
			a, b := issues[i], issues[j]
			if !a.Updated.Equal(b.Updated) {
				return a.Updated.After(b.Updated)
			}
			return a.ID < b.ID
		})
	case SortClosed:
		sort.Slice(issues, func(i, j int) bool {
			a, b := issues[i], issues[j]
			if !a.Closed.Equal(b.Closed) {
				return a.Closed.After(b.Closed)
			}
			return a.ID < b.ID
		})
	default:
		sortByWork(issues)
	}
}

// sortByWork orders by priority (most urgent first), then oldest first.
func sortByWork(issues []*Issue) {
	sort.Slice(issues, func(i, j int) bool { return less(issues[i], issues[j]) })
}

func less(a, b *Issue) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if !a.Created.Equal(b.Created) {
		return a.Created.Before(b.Created)
	}
	return a.ID < b.ID
}
