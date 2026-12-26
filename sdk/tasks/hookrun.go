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

// hookrun.go — hook orchestration: selecting the hooks for a transition,
// running each through the process seam, and interpreting the result into a
// decision (HOOK-SPEC §4/§6/§7). This is the imperative half of the hook
// system; the pure config/classification/payload pieces live in hooks.go,
// transition.go, and hookpayload.go. It calls the Store's runner and index but
// imports neither vfs nor os/syscall directly.
package tasks

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
)

// HookDeniedError is returned when a pre-hook refuses (or errors on) a
// transition; the mutation is aborted and nothing is written (HOOK-SPEC §6.2).
// It names the gate that refused and carries any hints gathered from hooks that
// allowed before it.
type HookDeniedError struct {
	Event   string   // the event being gated, e.g. "pre-close"
	Hook    string   // the denying hook's id
	IssueID string   // the issue the transition targeted
	Exit    int      // the hook's exit code (-1 when it never exited: spawn error/timeout)
	Reason  string   // the denial reason (the hook's message, or a synthesized one)
	Hints   []string // advisory hints from hooks that allowed before the denial
}

func (e *HookDeniedError) Error() string {
	return fmt.Sprintf("%s denied for %s by hook %q: %s", e.Event, e.IssueID, e.Hook, e.Reason)
}

// hookDecision is the interpreted outcome of one hook run.
type hookDecision int

const (
	decAllow hookDecision = iota // exit 0
	decDeny                      // well-formed refusal (exit 1-125)
	decError                     // hook misbehaved: 126/127, spawn failure, timeout, signal
)

// classifyResult maps an exec.Result to a decision, a message, and the exit
// code to report (HOOK-SPEC §6.1/§7). The message is a hint on allow and the
// reason on deny/error.
func classifyResult(res exec.Result) (dec hookDecision, message string, exit int) {
	switch res.Category {
	case exec.Completed:
		msg := hookMessage(res)
		switch {
		case res.ExitCode == 0:
			return decAllow, msg, 0
		case res.ExitCode <= 125:
			if msg == "" {
				msg = fmt.Sprintf("denied (exit %d)", res.ExitCode)
			}
			return decDeny, msg, res.ExitCode
		case res.ExitCode == 126 || res.ExitCode == 127:
			return decError, fmt.Sprintf("not executable (exit %d)", res.ExitCode), res.ExitCode
		default: // 128+N: a signal death encoded as an exit code (§6.1)
			return decError, fmt.Sprintf("killed by signal %d", res.ExitCode-128), res.ExitCode
		}
	case exec.Timeout:
		return decError, "timed out", -1
	case exec.SpawnError:
		return decError, fmt.Sprintf("could not execute: %v", res.Err), -1
	case exec.Signaled:
		return decError, fmt.Sprintf("killed by signal %d", res.Signal), 128 + res.Signal
	default:
		return decError, "failed", -1
	}
}

// hookMessage extracts a hook's plain-text message: stdout, or stderr when
// stdout is empty (HOOK-SPEC §6.1).
func hookMessage(res exec.Result) string {
	if m := strings.TrimSpace(string(res.Stdout)); m != "" {
		return m
	}
	return strings.TrimSpace(string(res.Stderr))
}

// hookEnv builds the extra environment variables for a hook process (HOOK-SPEC
// §4). They are layered on top of the inherited parent environment by the seam.
func hookEnv(event string, h compiledHook, issueID, storeDir string) []string {
	return []string{
		"TASKMGR_HOOK_EVENT=" + event,
		"TASKMGR_HOOK_ID=" + h.id,
		"TASKMGR_ISSUE_ID=" + issueID,
		"TASKMGR_STORE=" + storeDir,
		"TASKMGR_PAYLOAD_SCHEMA=" + strconv.Itoa(hookPayloadSchema),
	}
}

// runOne executes a single hook with the shared payload and returns its raw
// result. cwd is the repo root (HOOK-SPEC §3.2/§4).
func (s *Store) runOne(h compiledHook, event, issueID string, payload []byte, timeout time.Duration) exec.Result {
	return s.runner.Run(exec.Spec{
		Argv:    h.run,
		Dir:     s.hookDir(),
		Env:     hookEnv(event, h, issueID, s.dir),
		Stdin:   payload,
		Timeout: timeout,
	})
}

// hookDir is the working directory a hook process runs in: the project root
// (HOOK-SPEC §3.2), or the store's own data directory when that root is gone.
//
// A central store outlives the project directory it is registered for: the entry
// still matches and still opens (CONFIG-SPEC §3), and every issue file is
// intact. Handing the spawn a directory that does not exist fails it before the
// binary is ever reached, and the seam reports that as "could not execute" —
// naming the hook's own argv, which is fine. One global hook would then make
// every such store permanently un-writable, with an error pointing at the wrong
// thing entirely.
func (s *Store) hookDir() string {
	if fi, err := s.fs.Stat(s.root); err == nil && fi.IsDir() {
		return s.root
	}
	return s.dir
}

// hookRow builds a query.Row for newIss with ready/blocked computed against the
// store with newIss overlaid in memory (HOOK-SPEC §3.3). For a pre-hook the
// overlay makes the not-yet-written candidate visible; for a post-hook the
// committed store already reflects it, so the overlay is idempotent. idx is a
// pre-built hot index to reuse (shared with reference-checking); nil means build
// a fresh one — post-hooks pass nil so they read the committed store.
func (s *Store) hookRow(newIss *Issue, idx map[string]*Issue) (*issueRow, error) {
	if idx == nil {
		var err error
		idx, _, err = s.index()
		if err != nil {
			return nil, err
		}
	}
	idx[newIss.ID] = newIss // overlay the candidate
	return newIssueRow(newIss, idx, s.closedStatFn())
}

// selectHooks filters candidates to those whose `when` matches newIss, in
// merged-chain order (HOOK-SPEC §3.5). Hooks without a `when` always match; the store index is read
// only when at least one candidate has a `when` clause (and idx, when supplied,
// is reused instead of re-scanning).
func (s *Store) selectHooks(candidates []compiledHook, newIss *Issue, idx map[string]*Issue) ([]compiledHook, error) {
	needRow := false
	for _, h := range candidates {
		if h.when != nil {
			needRow = true
			break
		}
	}
	if !needRow {
		return candidates, nil
	}
	row, err := s.hookRow(newIss, idx)
	if err != nil {
		return nil, err
	}
	var out []compiledHook
	for _, h := range candidates {
		if h.when == nil || h.when.Match(row) {
			out = append(out, h)
		}
	}
	return out, nil
}

// runPre runs the pre-hooks for a transition, inside the write lock (HOOK-SPEC
// §4 step 4). It returns the hints gathered from hooks that allowed and, if a
// hook denies or errors, a *HookDeniedError carrying those hints — the caller
// must then abort the write. A non-nil error is an engine failure (e.g. reading
// the store to evaluate `when`), distinct from a denial. It is ErrStoreMoved
// when the store went away while the hooks ran: the write would otherwise create
// closed/ or content/ again, and an empty store with it, at the old path.
func (s *Store) runPre(hs *hookSet, event string, old, newIss *Issue, idx map[string]*Issue) (hints []string, denial *HookDeniedError, err error) {
	candidates := hs.forEvent(event)
	if len(candidates) == 0 {
		return nil, nil, nil
	}
	selected, err := s.selectHooks(candidates, newIss, idx)
	if err != nil {
		return nil, nil, err
	}
	if len(selected) == 0 {
		return nil, nil, nil
	}
	payload, err := buildHookPayload(event, old, newIss)
	if err != nil {
		return nil, nil, err
	}

	for _, h := range selected {
		res := s.runOne(h, event, newIss.ID, payload, hs.timeout)
		dec, msg, exit := classifyResult(res)
		s.logHook(event, h.id, newIss.ID, dec, res)
		if dec == decAllow {
			if msg != "" {
				hints = append(hints, msg)
			}
			continue
		}
		// First non-allow stops the chain and aborts (§4): deny or hook error.
		return hints, &HookDeniedError{
			Event: event, Hook: h.id, IssueID: newIss.ID,
			Exit: exit, Reason: msg, Hints: hints,
		}, nil
	}
	return hints, nil, s.orMoved(nil)
}

// runPost runs the post-hooks for a transition, after the write committed and
// outside the lock (HOOK-SPEC §4 step 7). Post-hooks are non-vetoing: a deny or
// error becomes a warning, never a rollback. It never returns an engine error —
// a failure to evaluate `when` post-write is itself surfaced as a warning, since
// the write has already happened.
func (s *Store) runPost(hs *hookSet, event string, old, newIss *Issue) (hints, warnings []string) {
	candidates := hs.forEvent(event)
	if len(candidates) == 0 {
		return nil, nil
	}
	// Post-hooks read the committed store (the write already happened), so they
	// build a fresh index rather than reusing the pre-write one.
	selected, err := s.selectHooks(candidates, newIss, nil)
	if err != nil {
		return nil, []string{fmt.Sprintf("post-hooks skipped: %v", err)}
	}
	if len(selected) == 0 {
		return nil, nil
	}
	payload, err := buildHookPayload(event, old, newIss)
	if err != nil {
		return nil, []string{fmt.Sprintf("post-hooks skipped: %v", err)}
	}

	for _, h := range selected {
		res := s.runOne(h, event, newIss.ID, payload, hs.timeout)
		dec, msg, _ := classifyResult(res)
		s.logHook(event, h.id, newIss.ID, dec, res)
		if dec == decAllow {
			if msg != "" {
				hints = append(hints, msg)
			}
			continue
		}
		warnings = append(warnings, fmt.Sprintf("post-hook %q: %s", h.id, msg))
	}
	return hints, warnings
}
