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

// Package storetest: shared store-invariant checker.
//
// AssertStoreInvariants is exported for use by any test that wants to verify
// cross-issue consistency after a mutation. It checks the four invariants that
// no single-operation test can verify on its own:
//
//  1. No ID exists in BOTH the hot directory and closed/ (split-brain, root cause C1).
//  2. No duplicate IDs within a partition.
//  3. The hot set contains NO issue whose status field is "closed".
//  4. Every referenced ID (parent, blocked_by, related) resolves to an existing
//     issue (hot or closed/) — no dangling refs.
//
// The checker is implemented via the public Store API (Dir()) plus a single
// ReadDir of the closed partition, taken through the filesystem the store was
// built on: the Mem for an L2 store, the OS filesystem for an L3 one. The public API
// cannot serve that scan, because a closed-scope list drops the closed copy of
// an ID that is also hot — the very state invariant 1 looks for.
package storetest

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// AssertStoreInvariants verifies the four store-wide consistency invariants
// described in the package doc. It calls t.Errorf (non-fatal) for each
// violation so all invariants are reported in a single test run.
//
// Intended usage: call after every mutating operation in a test, especially
// in table-driven lifecycle-matrix tests.
//
//	storetest.AssertStoreInvariants(t, store, fs)
//
// fs is the filesystem s was built on.
func AssertStoreInvariants(t testing.TB, s *tasks.Store, fs vfs.FS) {
	t.Helper()

	violations, err := storeInvariantViolations(s, fs)
	if err != nil {
		t.Errorf("AssertStoreInvariants: %v", err)
		return
	}
	for _, v := range violations {
		t.Errorf("%s", v)
	}
}

// storeInvariantViolations is the checker itself: it returns one message per
// violated invariant, in the order the package doc lists them, and an error only
// when the store could not be read at all.
//
// AssertStoreInvariants is the caller every test uses; this split exists so the
// checker's own tests can observe what it found. testing.TB cannot be
// implemented outside the testing package, so a checker that only ever calls
// t.Errorf can be proven to run but never proven to still detect anything — and
// a checker that silently stopped detecting would keep every caller green.
func storeInvariantViolations(s *tasks.Store, fs vfs.FS) ([]string, error) {
	var out []string

	// --- collect the hot (active) set via the public API --------------------
	hotIssues, err := s.All()
	if err != nil {
		return nil, fmt.Errorf("All() failed: %w", err)
	}

	// A filesystem that does not hold the store would read as an empty closed/
	// and turn invariants 1 and 4 off without a sign. Every store in these
	// tests sits at the same path, so the path alone proves nothing: each hot
	// issue file must be there too.
	if _, err := fs.Stat(s.Dir()); err != nil {
		return nil, fmt.Errorf("the filesystem passed does not hold the store at %s: %w", s.Dir(), err)
	}
	for _, iss := range hotIssues {
		if _, err := fs.Stat(filepath.Join(s.Dir(), iss.ID+tasks.FileExt)); err != nil {
			return nil, fmt.Errorf("the filesystem passed does not hold the store at %s: %w", s.Dir(), err)
		}
	}

	// --- collect the closed set via direct directory scan -------------------
	// The scan reads the store's own filesystem because the closed partition is
	// not exposed by the public Store API.
	closedDir := filepath.Join(s.Dir(), "closed")
	closedIssues, err := readClosedIssues(fs, closedDir)
	if err != nil {
		return nil, fmt.Errorf("reading closed/ failed: %w", err)
	}

	// --- invariant 2: no duplicate IDs within a partition -------------------
	hotByID := make(map[string]*tasks.Issue, len(hotIssues))
	for _, iss := range hotIssues {
		if _, dup := hotByID[iss.ID]; dup {
			out = append(out, fmt.Sprintf("invariant violated: duplicate ID %q in hot dir", iss.ID))
		}
		hotByID[iss.ID] = iss
	}

	closedByID := make(map[string]*tasks.Issue, len(closedIssues))
	for _, iss := range closedIssues {
		if _, dup := closedByID[iss.ID]; dup {
			out = append(out, fmt.Sprintf("invariant violated: duplicate ID %q in closed/", iss.ID))
		}
		closedByID[iss.ID] = iss
	}

	// --- invariant 1: no ID in BOTH hot and closed/ (C1 split-brain) --------
	// Iterated over the sorted hot slice rather than the map so the report is
	// stable across runs.
	for _, iss := range hotIssues {
		if _, inClosed := closedByID[iss.ID]; inClosed {
			out = append(out, fmt.Sprintf(
				"invariant C1 violated: ID %q exists in BOTH hot dir and closed/ (split-brain)", iss.ID))
		}
	}

	// --- invariant 3: hot set must not contain a closed-status issue ---------
	for _, iss := range hotIssues {
		if iss.Status == tasks.StatusClosed {
			out = append(out, fmt.Sprintf(
				"invariant violated: hot-dir issue %q has status %q — closed issues must live in closed/",
				iss.ID, iss.Status))
		}
	}

	// allExists reports whether refID is found in hot or closed/.
	allExists := func(refID string) bool {
		if _, ok := hotByID[refID]; ok {
			return true
		}
		_, ok := closedByID[refID]
		return ok
	}

	// --- invariant 4: no dangling references --------------------------------
	allIssues := append(hotIssues, closedIssues...) //nolint:gocritic // not appending to hotIssues slice
	for _, iss := range allIssues {
		if iss.Parent != "" && !allExists(iss.Parent) {
			out = append(out, fmt.Sprintf("invariant violated: issue %q has dangling parent ref %q", iss.ID, iss.Parent))
		}
		for _, blk := range iss.BlockedBy {
			if !allExists(blk) {
				out = append(out, fmt.Sprintf("invariant violated: issue %q has dangling blocked_by ref %q", iss.ID, blk))
			}
		}
		for _, rel := range iss.Related {
			if !allExists(rel) {
				out = append(out, fmt.Sprintf("invariant violated: issue %q has dangling related ref %q", iss.ID, rel))
			}
		}
	}
	return out, nil
}

// readClosedIssues reads and parses all issue .md files in closedDir.
// Returns an empty slice if closedDir does not exist.
func readClosedIssues(fs vfs.FS, closedDir string) ([]*tasks.Issue, error) {
	entries, err := fs.ReadDir(closedDir)
	if err != nil {
		if vfs.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("ReadDir %s: %w", closedDir, err)
	}
	var issues []*tasks.Issue
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, tasks.FileExt) {
			continue
		}
		// Parse the closed copy itself: s.Get prefers the hot copy of an ID,
		// and a split-brain ID has both.
		path := filepath.Join(closedDir, name)
		data, err := fs.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		iss, err := tasks.Unmarshal(data)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		issues = append(issues, iss)
	}
	return issues, nil
}
