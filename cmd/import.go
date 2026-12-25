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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/hk9890/task-manager/sdk/tasks"
)

var importFlags struct {
	file     string
	batch    bool
	runHooks bool
}

// importEnvelope is the stable JSON shape a source adapter (e.g. Jira, GitHub)
// emits per issue. All source-specific logic lives in the adapter; taskmgr only
// validates this envelope and writes it. Timestamps are RFC3339.
type importEnvelope struct {
	SourceID    string            `json:"source_id,omitempty"` // echoed back in the result, not stored
	ID          string            `json:"id,omitempty"`        // optional caller-supplied taskmgr ID
	Title       string            `json:"title"`
	Description string            `json:"description,omitempty"`
	Type        string            `json:"type,omitempty"`
	Priority    *int              `json:"priority,omitempty"`
	Status      string            `json:"status,omitempty"`
	Assignee    string            `json:"assignee,omitempty"`
	Creator     string            `json:"creator,omitempty"`
	Agent       string            `json:"agent,omitempty"`
	Session     string            `json:"session,omitempty"`
	Labels      []string          `json:"labels,omitempty"`
	Parent      string            `json:"parent,omitempty"`
	BlockedBy   []string          `json:"blocked_by,omitempty"`
	Related     []string          `json:"related,omitempty"`
	CreatedAt   string            `json:"created_at,omitempty"`
	UpdatedAt   string            `json:"updated_at,omitempty"`
	ClosedAt    string            `json:"closed_at,omitempty"`
	CloseReason string            `json:"close_reason,omitempty"`
	Comments    []commentEnvelope `json:"comments,omitempty"`
}

type commentEnvelope struct {
	Author    string `json:"author,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Session   string `json:"session,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	Body      string `json:"body"`
}

// importResult is the per-record outcome reported back to the caller, so it can
// build a source-ID → taskmgr-ID map.
type importResult struct {
	SourceID string `json:"source_id,omitempty"`
	ID       string `json:"id,omitempty"`
	Store    string `json:"store,omitempty"`
	Error    string `json:"error,omitempty"`

	// Hints and Warnings carry hook output, as every other mutation's JSON does
	// (CLI-SPEC §6, HOOK-SPEC §6.2). They matter most here: the caller of
	// `import --run-hooks` is a migration adapter reading JSON, and without
	// these a post-hook that failed on an imported issue left exit 0 and a
	// result object with no trace of it. In --batch there is no human branch to
	// fall back on, so the loss was total.
	Hints    []string `json:"hints,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

func parseImportTime(field, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: invalid RFC3339 timestamp %q", field, s)
	}
	return t.UTC(), nil
}

func (e importEnvelope) toInput() (tasks.ImportInput, error) {
	created, err := parseImportTime("created_at", e.CreatedAt)
	if err != nil {
		return tasks.ImportInput{}, err
	}
	updated, err := parseImportTime("updated_at", e.UpdatedAt)
	if err != nil {
		return tasks.ImportInput{}, err
	}
	closed, err := parseImportTime("closed_at", e.ClosedAt)
	if err != nil {
		return tasks.ImportInput{}, err
	}
	in := tasks.ImportInput{
		ID:          e.ID,
		Title:       e.Title,
		Description: e.Description,
		Type:        tasks.Type(e.Type),
		Priority:    e.Priority,
		Status:      tasks.Status(e.Status),
		Assignee:    e.Assignee,
		Creator:     e.Creator,
		Agent:       e.Agent,
		Session:     e.Session,
		Labels:      e.Labels,
		Parent:      e.Parent,
		BlockedBy:   e.BlockedBy,
		Related:     e.Related,
		Created:     created,
		Updated:     updated,
		Closed:      closed,
		CloseReason: e.CloseReason,
	}
	for i, c := range e.Comments {
		cCreated, err := parseImportTime(fmt.Sprintf("comments[%d].created_at", i), c.CreatedAt)
		if err != nil {
			return tasks.ImportInput{}, err
		}
		in.Comments = append(in.Comments, tasks.ImportComment{
			Author:  c.Author,
			Agent:   c.Agent,
			Session: c.Session,
			Created: cCreated,
			Body:    c.Body,
		})
	}
	return in, nil
}

var importCmd = &cobra.Command{
	Use:   "import",
	Short: "Import a complete issue (status, timestamps, comments) from an external system",
	Long: `Import writes a complete, externally-sourced issue verbatim — its final status
(including closed), original timestamps, labels, edges, and full comment log — in
a single validated write. It is the low-level primitive a migration adapter
(e.g. Jira, GitHub) drives: the adapter does all source-specific mapping and emits
the import envelope; taskmgr validates it against the data model and writes it.

The envelope is JSON on stdin (or --file). Edge fields (parent, blocked_by,
related) are taskmgr IDs that must already exist, so import in dependency order.
With --batch the input is a stream of JSON objects (NDJSON or concatenated); each
is imported independently (best-effort) and a {source_id, id, error} result is
emitted per record.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		data, err := readFileOrStdin(importFlags.file)
		if err != nil {
			return err
		}

		if importFlags.batch {
			return runImportBatch(s, data)
		}

		var e importEnvelope
		dec := envelopeDecoder(data)
		if err := dec.Decode(&e); err != nil {
			return fmt.Errorf("parse import envelope: %w", err)
		}
		if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
			return errors.New("the input holds more than one envelope; import a stream with --batch")
		}
		in, err := e.toInput()
		if err != nil {
			return err
		}
		in.RunHooks = importFlags.runHooks
		res, err := s.Import(in)
		if err != nil {
			return mutationError(err)
		}
		if flagJSON {
			return printJSON(importResult{
				SourceID: e.SourceID,
				ID:       res.Issue.ID,
				Store:    s.Name(),
				Hints:    res.Hints,
				Warnings: res.Warnings,
			})
		}
		_, _ = fmt.Fprintf(stdout, "Imported %s\n", issueLink(s.Name(), res.Issue.ID))
		printNotes(res.Hints, res.Warnings)
		return nil
	},
}

// envelopeDecoder reads envelopes from data and refuses a key the envelope does
// not have: a misspelt edge or timestamp would otherwise be dropped, and the
// issue imported without it.
func envelopeDecoder(data []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec
}

// runImportBatch imports a stream of envelopes best-effort: a record that fails
// to decode/validate/import is reported with its error and the rest continue.
// Only input that is not JSON ends the stream, because no next record can be
// found after it. The source-ID → taskmgr-ID map is always printed (JSON); a
// non-zero exit signals that at least one record failed.
func runImportBatch(s *tasks.Store, data []byte) error {
	dec := envelopeDecoder(data)
	results := []importResult{}
	failures := 0
	var broken error
	for {
		var e importEnvelope
		err := dec.Decode(&e)
		if errors.Is(err, io.EOF) {
			break
		}
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			broken = fmt.Errorf("parse import stream after record %d: %w; nothing after it was read", len(results), err)
			break
		}
		var in tasks.ImportInput
		if err == nil {
			in, err = e.toInput()
		}
		if err == nil {
			in.RunHooks = importFlags.runHooks
			var res *tasks.MutationResult
			res, err = s.Import(in)
			if err == nil {
				results = append(results, importResult{
					SourceID: e.SourceID,
					ID:       res.Issue.ID,
					Store:    s.Name(),
					Hints:    res.Hints,
					Warnings: res.Warnings,
				})
				continue
			}
		}
		failed := importResult{SourceID: e.SourceID, Error: err.Error()}
		var denied *tasks.HookDeniedError
		if errors.As(err, &denied) {
			failed.Hints = denied.Hints
		}
		results = append(results, failed)
		failures++
	}
	if err := printJSON(results); err != nil {
		return err
	}
	if failures > 0 {
		return errors.Join(fmt.Errorf("import: %d of %d records failed", failures, len(results)), broken)
	}
	return broken
}

func init() {
	f := importCmd.Flags()
	f.StringVar(&importFlags.file, "file", "-", `read the import envelope from a file ("-" for stdin)`)
	f.BoolVar(&importFlags.batch, "batch", false, "import a stream of envelopes (NDJSON), best-effort")
	f.BoolVar(&importFlags.runHooks, "run-hooks", false, "run lifecycle hooks for each imported issue (default: omit)")
	rootCmd.AddCommand(importCmd)
}
