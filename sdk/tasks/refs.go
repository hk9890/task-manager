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

// refs.go — the pure rules for the references and edges of an issue: parent,
// blocked_by and related.
//
// Plain functions over an issue index, a closedStat and a lookup of the stored
// issue. The methods that supply those are in store.go.

package tasks

import (
	"errors"
	"fmt"
	"slices"
)

// edgeList selects the stored edge slice an edge mutation operates on. The four
// edge methods differ only in which slice they touch, what a self-edge is
// called, and which op name an I/O failure logs — everything else is addEdge
// and removeEdge in store.go.
type edgeList func(*Issue) *[]string

func blockedByOf(iss *Issue) *[]string { return &iss.BlockedBy }
func relatedOf(iss *Issue) *[]string   { return &iss.Related }

// dropEdge removes every occurrence of target from *l in place, reporting
// whether it removed anything. The report is what keeps a no-op removal from
// bumping Updated and rewriting the file (SDK-SPEC §6).
//
// The filter reuses the slice's own backing array, so it overwrites whatever
// else points into it. Every caller today passes a list freshly loaded by
// getMutable or Get, and cloneIssue deep-copies the three edge slices, so no
// pre-image shares the array — a hook's `old` is unaffected. A future caller
// that filters a list it does not own would corrupt the other view of it
// silently: give it slices.DeleteFunc on a clone rather than this.
func dropEdge(l *[]string, target string) bool {
	kept := (*l)[:0]
	changed := false
	for _, v := range *l {
		if v == target {
			changed = true
			continue
		}
		kept = append(kept, v)
	}
	*l = kept
	return changed
}

// checkRefs verifies that every referenced ID exists and that the issue's
// blockers and its parent create no cycle. idx holds iss.
//
// A reference is valid if the target ID is in the hot (active) index OR in the
// closed/ partition. A reference to an ID present in neither partition is a
// dangling reference and is returned as a *ValidationError. This implements
// TASK-STORAGE-SPEC §9/§10: closed refs are valid; a write that introduces a
// dangling ref or a cycle is refused.
//
// Like validateWrite, it refuses what the write introduces: a dangling
// reference or a cycle in an edge list the write leaves as stored is passed
// through, so the issue stays editable and the edge itself stays repairable.
func checkRefs(iss *Issue, idx map[string]*Issue, isInClosed closedStat, stored storedIssue) error {
	var violations []*ValidationError
	if iss.Parent != "" {
		exists, err := refExists(idx, isInClosed, iss.Parent)
		if err != nil {
			return err
		}
		if !exists {
			violations = append(violations, dangling("parent", iss.Parent))
		} else if cycle := findParentCycle(idx, iss.ID); cycle != "" {
			violations = append(violations, invalid("parent", "parent cycle: %s", cycle))
		}
	}
	for _, id := range iss.BlockedBy {
		exists, err := refExists(idx, isInClosed, id)
		if err != nil {
			return err
		}
		if !exists {
			violations = append(violations, dangling("blocked_by", id))
		}
	}
	for _, id := range iss.Related {
		exists, err := refExists(idx, isInClosed, id)
		if err != nil {
			return err
		}
		if !exists {
			violations = append(violations, dangling("related", id))
		}
	}
	if cycle := cycleViolation(idx, iss.ID); cycle != nil {
		violations = append(violations, cycle)
	}
	return firstIntroduced(iss, violations, edgesUnchanged, stored)
}

// reopenCycle refuses the reopen of iss when that makes a dependency cycle live.
// It looks up only the issues that the blockers of iss lead to, and open returns
// ErrNotFound for one that is not in the hot directory. An issue there with a
// closed status counts as closed (TASK-STORAGE-SPEC §5) and ends the walk.
//
// A self-edge is no such cycle: only iss holds it, and iss takes no edit while it
// is closed, so a refusal would keep it closed for good.
func reopenCycle(iss *Issue, open storedIssue) error {
	start := cloneIssue(iss)
	dropEdge(&start.BlockedBy, iss.ID)
	reached := map[string]*Issue{iss.ID: start}
	pending := slices.Clone(start.BlockedBy)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reached[id] != nil {
			continue
		}
		blocker, err := open(id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !blocker.IsClosed() {
			reached[id] = blocker
			pending = append(pending, blocker.BlockedBy...)
		}
	}
	if cycle := findCycle(reached, iss.ID); cycle != "" {
		return invalid("blocked_by", "dependency cycle: %s; this issue is closed, so remove another step of it with 'taskmgr dep rm'", cycle)
	}
	return nil
}

// refExists reports whether an ID is resolvable: either in the hot index idx or
// in the closed/ partition.
func refExists(idx map[string]*Issue, isInClosed closedStat, id string) (bool, error) {
	if _, ok := idx[id]; ok {
		return true, nil
	}
	return isInClosed(id)
}

// dangling is the violation of an edge value that names no issue.
func dangling(field, ref string) *ValidationError {
	ve := invalid(field, "referenced issue %q does not exist", ref)
	ve.ref = &ref
	return ve
}

// cycleViolation is the violation of the dependency cycle findCycle reports
// from id, or nil when there is none.
func cycleViolation(idx map[string]*Issue, id string) *ValidationError {
	cycle := findCycle(idx, id)
	if cycle == "" {
		return nil
	}
	return invalid("blocked_by", "dependency cycle: %s", cycle)
}

// edgesUnchanged is fieldUnchanged for the reference and cycle checks. The
// edges of a closed issue are outside the graph those checks walk, so a reopen
// brings every one of them into it.
func edgesUnchanged(field string, prev, next *Issue) bool {
	return prev.Status.IsClosed() == next.Status.IsClosed() && fieldUnchanged(field, prev, next)
}

// storedEdgeFault rewords the refusal of an add when the fault is in the list
// as stored: iss carries that list, without target, and idx holds iss. The
// caller did not pass the value at fault and cannot tell from the bare message
// that it is in the file, so the message says it is stored and names removeCmd,
// the command that removes it. It names the command only: a stored value is
// text nobody checked, and a command line built from it could be pasted into a
// shell. A fault the add itself introduces is returned unchanged.
//
// A stored value that names no issue is read from the violation. Every other
// fault is stored when the list without target has the same one, which the
// field and cycle checks answer from memory, so the refusal adds no file access
// to the in-lock path (docs/REVIEWING.md).
func storedEdgeFault(err error, iss *Issue, idx map[string]*Issue, target, field, selfMsg, removeCmd string) error {
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Field != field {
		return err
	}
	var fault string
	switch {
	case ve.ref != nil && *ve.ref == target:
		return err
	case ve.ref != nil && validIssueID(*ve.ref):
		fault = fmt.Sprintf("value %q references an issue that does not exist", *ve.ref)
	case ve.ref != nil:
		fault = fmt.Sprintf("value %q is not a valid issue ID", *ve.ref)
	case !storedHas(iss, idx, ve):
		return err
	case ve.Message == selfMsg:
		fault = fmt.Sprintf("value %q names the issue itself", iss.ID)
	default:
		fault = ve.Message
	}
	return invalid(field, "stored %s; remove it with 'taskmgr %s'", fault, removeCmd)
}

// storedHas reports whether iss carries the violation ve: one of its field
// violations, or its dependency cycle. Neither needs a file access, and the
// graph is walked only for a violation the field checks do not have.
func storedHas(iss *Issue, idx map[string]*Issue, ve *ValidationError) bool {
	same := func(v *ValidationError) bool { return v != nil && *v == *ve }
	return slices.ContainsFunc(fieldViolations(iss), same) || same(cycleViolation(idx, iss.ID))
}
