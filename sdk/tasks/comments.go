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

// comments.go — the comment log: the public *Store methods and the sidecar
// append/read/resolve primitives underneath them.
//
// The comment sidecar is an append-only multi-document YAML stream stored at
// .tasks/comments/<id>.yml. Each YAML document represents one comment
// (original, edit revision, or tombstone). No prior document is ever rewritten.
//
// Rules (load-bearing):
//   - appendCommentDocs uses vfs.Append (O_APPEND + fsync) — never rewrite.
//   - All disk access goes through the vfs.FS seam; no os import here.
//   - resolveComments and sanitizeCommentBody are PURE: no FS, no os import.
//   - newCommentID is pure: random, no stream read.
//   - migratedCommentID is pure: content-derived, so a retried migration is
//     idempotent (see migrateInlineComments).

import (
	"bytes"
	"fmt"
	"hash/fnv"
	iofs "io/fs"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

const (
	// commentsDirName is the subdirectory holding all comment sidecars.
	commentsDirName = "comments"
	// commentFileExt is the extension for sidecar files.
	commentFileExt = ".yml"
	// docSeparator is the multi-document YAML stream separator, at column 0.
	docSeparator = "---\n"
	// commentIDLen is the length of a comment id in base36 characters. Every
	// producer must match TASK-STORAGE-SPEC §4.4's `^[0-9a-z]{8}$`.
	commentIDLen = 8
	// maxActorFieldLen bounds a comment's author, agent and session, matching the
	// issue-level bound on the same three concepts (TASK-STORAGE-SPEC §4.3).
	maxActorFieldLen = 128
)

// commentsPath returns the path to the sidecar file for issue id.
func (s *Store) commentsPath(id string) string {
	return filepath.Join(s.dir, commentsDirName, id+commentFileExt)
}

// commentOnDisk is the on-disk YAML shape for a single comment document.
// Field order is normative; omitempty keeps the output minimal.
type commentOnDisk struct {
	ID       string `yaml:"id"`
	Author   string `yaml:"author,omitempty"`
	Agent    string `yaml:"agent,omitempty"`
	Session  string `yaml:"session,omitempty"`
	Created  string `yaml:"created"` // RFC3339 UTC whole seconds
	Replaces string `yaml:"replaces,omitempty"`
	Deleted  bool   `yaml:"deleted,omitempty"`
	Body     string `yaml:"body,omitempty"`
}

// marshalCommentDoc encodes a single Comment into the bytes that will be
// appended to the sidecar stream (--- separator + YAML document). The body
// is forced into a YAML literal block scalar (body: |) so that no
// double-quoted, \n-escaped one-liner can appear in the sidecar.
func marshalCommentDoc(c Comment) []byte {
	created := formatTimestamp(c.Created)

	// Build a yaml.Node tree for every doc so all scalars (the ISO-8601 created
	// timestamp included) emit unquoted, and the body can force LiteralStyle.
	// Struct encoding would quote created as a yaml.v3 !!timestamp.
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	addScalar := func(key, val string) {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Value: val},
		)
	}
	addScalar("id", c.ID)
	if c.Author != "" {
		addScalar("author", c.Author)
	}
	if c.Agent != "" {
		addScalar("agent", c.Agent)
	}
	if c.Session != "" {
		addScalar("session", c.Session)
	}
	addScalar("created", created)
	if c.Replaces != "" {
		addScalar("replaces", c.Replaces)
	}
	if c.Deleted {
		// Tombstone: deleted: true, no body.
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "deleted"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"},
		)
	} else {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "body"},
			&yaml.Node{Kind: yaml.ScalarNode, Value: c.Body, Style: yaml.LiteralStyle},
		)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		panic(fmt.Sprintf("marshalCommentDoc node encode: %v", err))
	}
	_ = enc.Close()

	return append([]byte(docSeparator), indentTabBlocks(buf.Bytes())...)
}

// appendCommentDocs serializes docs and appends them to the sidecar at path with
// one vfs.Append (O_APPEND + fsync), so they land together or not at all. It
// ensures the comments directory exists. Must be called while holding the store
// lock.
func appendCommentDocs(fs vfs.FS, path string, docs ...Comment) error {
	// Ensure the comments/ directory exists (lazy creation).
	dir := filepath.Dir(path)
	if err := fs.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("comments dir: %w", err)
	}
	var stream []byte
	for _, doc := range docs {
		stream = append(stream, marshalCommentDoc(doc)...)
	}
	return fs.Append(path, stream, 0o644)
}

// readCommentStream reads the sidecar at path and returns all comment
// documents in append order (raw stream, no resolution). Returns an empty
// slice if the file does not exist (the sidecar is created lazily).
func readCommentStream(fs vfs.FS, path string) ([]Comment, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if vfs.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read comment sidecar %s: %w", path, err)
	}
	return parseCommentStream(data)
}

// parseCommentStream decodes a raw multi-document YAML stream (the bytes of a
// sidecar file) and returns all comments in append order. This is a pure
// function used by both readCommentStream and tests.
//
// A checkout with core.autocrlf turns the line endings of a sidecar into CRLF.
// They are read as LF: a stored body never holds a CR (sanitizeCommentBody).
func parseCommentStream(data []byte) ([]Comment, error) {
	data = indentTabBlocks(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	// Split on "---\n" at column 0. The first element before the first "---"
	// is empty (sidecars always start with "---\n"); we skip empty segments.
	parts := splitDocStream(data)

	var out []Comment
	for _, part := range parts {
		if len(strings.TrimSpace(part)) == 0 {
			continue
		}
		var d commentOnDisk
		if err := yaml.Unmarshal([]byte(part), &d); err != nil {
			return nil, fmt.Errorf("parse comment document: %w", err)
		}
		created, tsErr := parseTimestamp(d.Created)
		if tsErr != nil {
			return nil, fmt.Errorf("comment %s: bad created timestamp %q: %w", d.ID, d.Created, tsErr)
		}
		out = append(out, Comment{
			ID:       d.ID,
			Author:   d.Author,
			Agent:    d.Agent,
			Session:  d.Session,
			Created:  created,
			Replaces: d.Replaces,
			Deleted:  d.Deleted,
			Body:     d.Body,
		})
	}
	return out, nil
}

// splitDocStream splits a YAML multi-document stream on "---\n" at column 0
// (i.e. at the start of the data or immediately after a newline), returning
// the raw text of each document (without the separator line).
//
// A "---\n" that appears inside a block scalar is always indented (it is
// content under "body: |"), so it never appears at column 0 and will not be
// treated as a document boundary.
func splitDocStream(data []byte) []string {
	// Use the newline-prefixed separator "\n---\n" to match only at column 0.
	// Handle the first document specially: if the stream starts with "---\n"
	// we consume that prefix and proceed.
	newlineSep := []byte("\n---\n")
	startSep := []byte("---\n")

	// Strip a leading "---\n" if present (standard for our sidecars).
	data = bytes.TrimPrefix(data, startSep)

	var parts []string
	for {
		idx := bytes.Index(data, newlineSep)
		if idx < 0 {
			parts = append(parts, string(data))
			break
		}
		// The part is everything up to (but not including) the "\n---\n".
		// We include the "\n" at idx as the last byte of the segment.
		parts = append(parts, string(data[:idx+1]))
		data = data[idx+len(newlineSep):]
	}
	return parts
}

// parseTimestamp parses an RFC3339 UTC timestamp string of the form
// "2006-01-02T15:04:05Z". This is the inverse of the format used by
// marshalCommentDoc.
func parseTimestamp(s string) (time.Time, error) {
	return time.Parse(storageTimeLayout, s)
}

// resolveComments collapses a raw comment stream into the effective list:
// each replaces-chain is reduced to its newest document (later append wins
// on duplicate replaces); tombstones (Deleted: true) are omitted.
//
// Cycle safety: the sidecar is human-/git-merge-editable (TASK-STORAGE-SPEC
// §4.4), so a bad merge or hand-edit can introduce a replaces cycle (A→B→A
// or A→A). This function guards every chain-following loop with a visited-set
// bounded by len(stream). On detecting a revisit the current node is treated
// as its own chain root — the resolution degrades gracefully instead of
// hanging. No panic, no error: the caller receives a best-effort effective
// log.
//
// Dangling replaces: if a document's replaces target is absent from the
// stream (e.g. a sidecar truncated by a bad merge), the document is treated
// as its own root and survives as an independent comment. This is intentional
// fail-open behaviour.
//
// This is a PURE function: no I/O, no imports of os or vfs.
func resolveComments(stream []Comment) []Comment {
	if len(stream) == 0 {
		return nil
	}

	// replacedBy maps a comment ID to the ID of the document that replaces it.
	// When two documents replace the same ID, the later one (higher index) wins.
	replacedBy := make(map[string]string, len(stream))
	for _, c := range stream {
		if c.Replaces != "" {
			replacedBy[c.Replaces] = c.ID
		}
	}

	// Build a lookup by ID so we can follow chains.
	byID := make(map[string]Comment, len(stream))
	for _, c := range stream {
		byID[c.ID] = c
	}

	// For each document in stream order, determine if it is the current
	// effective version of its chain:
	//   - A document is a "root" if it doesn't replace anything (Replaces == "").
	//   - A document is "current" if nothing replaces it (not in replacedBy).
	//   - We only emit a document if it is current AND not a tombstone.
	//
	// To preserve original position order (the spec says position gives sequence
	// and callers expect append-order), we walk the stream in order and emit
	// the chain's winner at the position of the chain root.

	// Find the chain root for every document (the original document in the chain).
	chainRoot := make(map[string]string, len(stream)) // id → root id
	for _, c := range stream {
		if c.Replaces == "" {
			chainRoot[c.ID] = c.ID
		}
	}
	// Propagate roots through the chain.
	// Guard: use a per-walk visited set to break cycles. A cycle exists when we
	// revisit a node we have already stepped through on this walk. The visited
	// set is bounded by len(stream), so the loop terminates in O(n).
	for _, c := range stream {
		if c.Replaces != "" {
			// Follow the chain to find the root.
			root := c.Replaces
			visited := make(map[string]struct{}, len(stream))
			visited[c.ID] = struct{}{}
			for {
				if _, cycle := visited[root]; cycle {
					// Cycle detected: treat the current node as its own root
					// rather than looping forever.
					chainRoot[c.ID] = c.ID
					break
				}
				if r, ok := chainRoot[root]; ok {
					chainRoot[c.ID] = r
					break
				}
				// root not yet resolved; look for what replaces it.
				prev, ok2 := byID[root]
				if !ok2 || prev.Replaces == "" {
					// Dangling or terminal: treat root as the chain root.
					// Dangling (ok2 == false): target absent from stream —
					// fail-open, the current node becomes its own root.
					chainRoot[c.ID] = root
					break
				}
				visited[root] = struct{}{}
				root = prev.Replaces
			}
		}
	}

	// Find the winning (newest) document for each chain root.
	// Because we iterate stream in order, the last winner assignment wins.
	winner := make(map[string]string, len(stream)) // root id → winning id
	for _, c := range stream {
		root := chainRoot[c.ID]
		winner[root] = c.ID
	}

	// Emit in stream order, at the position of each chain root.
	// We only emit the winner for each root, and only if it is not a tombstone.
	seen := make(map[string]bool, len(stream))
	var out []Comment
	for _, c := range stream {
		root := chainRoot[c.ID]
		if seen[root] {
			continue
		}
		seen[root] = true

		winnerID := winner[root]
		w := byID[winnerID]
		if w.Deleted {
			continue // tombstone: omit
		}
		out = append(out, w)
	}
	return out
}

// sanitizeCommentBody normalizes a comment body for storage:
//   - converts CRLF and bare CR to LF
//   - strips trailing whitespace from every line, the Unicode line breaks
//     included (unicodeLineBreaks)
//
// Sanitization ensures YAML emits a block scalar (body: |) instead of a
// double-quoted one-liner. Trailing-space markdown hard breaks are not
// preserved (accepted trade-off per TASK-STORAGE-SPEC §4.4 rule 4).
//
// This is a PURE function: no I/O.
func sanitizeCommentBody(body string) string {
	// Normalize line endings: CRLF → LF, then bare CR → LF.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")

	// Strip trailing whitespace from each line.
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t"+unicodeLineBreaks)
	}
	return strings.Join(lines, "\n")
}

// newCommentID returns a random 8-character lowercase alphanumeric token
// matching ^[0-9a-z]{8}$. It does NOT read the stream; per-issue collisions
// are negligible given the ~36^8 keyspace.
func newCommentID() string {
	return randToken(commentIDLen)
}

// migratedCommentID returns the sidecar id for one legacy inline comment,
// derived from that comment's own content and its position in the frontmatter
// list. It matches ^[0-9a-z]{8}$ like every other comment id.
//
// It is deliberately not newCommentID. migrateInlineComments appends every
// comment to the sidecar before it rewrites the .md, and the two halves are
// separately durable (TASK-STORAGE-SPEC §4.4 rule 7), so a crash between them
// leaves the sidecar migrated while the .md still carries the inline list —
// and the migration runs again on the next write. Random ids would
// make the second run's documents look like new comments and every comment
// would be read twice. A content-derived id lands on what the sidecar already
// holds, which is what lets the migration skip it.
//
// index is part of the digest so two legacy comments identical in author,
// timestamp and body still get distinct ids. It is stable across attempts
// because the .md — and so the list it holds — is untouched until the final
// write.
//
// The digest is FNV-1a, not a cryptographic hash: this is a dedup key for a
// handful of comments on one issue, not a security boundary.
//
// This is a PURE function: no I/O.
func migratedCommentID(lc legacyComment, index int) string {
	h := fnv.New64a()
	// Length-prefix each field so no two distinct legacy comments can produce
	// the same byte stream (author "ab" + body "c" must not digest as "a" + "bc").
	for _, f := range []string{lc.Author, lc.Created, lc.Body} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(f), f)
	}
	_, _ = fmt.Fprintf(h, "#%d", index)

	v := h.Sum64()
	base := uint64(len(idAlphabet))
	out := make([]byte, commentIDLen)
	for i := range out {
		out[i] = idAlphabet[v%base]
		v /= base
	}
	return string(out)
}

// validateCommentBody verifies that a comment body, after sanitization, will
// not serialize as a double-quoted YAML scalar (TASK-STORAGE-SPEC §10, §4.4 rule 4).
// Bodies containing control characters (NUL, ESC, etc.) force YAML to emit
// a double-quoted, \n-escaped scalar and are therefore rejected.
//
// It also enforces the size cap. Comments never overflow to a content sidecar
// the way issue bodies do (TASK-STORAGE-SPEC §4.6): one sidecar holds an issue's
// whole comment stream, so an unbounded comment would be re-parsed on every read
// of every comment on that issue, and an overflowing one would need a per-comment
// file whose lifetime had to track edits and tombstones. A body too large for a
// comment belongs in a doc issue, related to this one.
//
// This is a PURE function: no I/O, no os import.
func validateCommentBody(body string) error {
	if len(body) > MaxCommentBody {
		return invalid("body", "must be at most %d bytes, got %d (large content belongs in a doc issue, not a comment)", MaxCommentBody, len(body))
	}
	for _, r := range body {
		// Control characters other than HT (\t) and LF (\n) force double-quoting.
		if r < 0x20 && r != '\t' && r != '\n' {
			return invalid("body", "body contains a control character (0x%02x) that would force a double-quoted YAML scalar", r)
		}
		// DEL character.
		if r == 0x7f {
			return invalid("body", "body contains DEL (0x7f) which would force a double-quoted YAML scalar")
		}
	}
	return nil
}

// validateActorField enforces the shared constraint on a comment's author,
// agent and session (TASK-STORAGE-SPEC §4.4): at most 128 characters,
// a single line, no control characters. The issue-level equivalents are in
// fieldViolations; a comment is not an *Issue, so it cannot reuse them.
//
// This is a PURE function.
func validateActorField(field, value string) error {
	if len([]rune(value)) > maxActorFieldLen {
		return invalid(field, "must be at most %d characters, got %d", maxActorFieldLen, len([]rune(value)))
	}
	if strings.ContainsRune(value, '\n') {
		return invalid(field, "must be a single line (no newline characters)")
	}
	if hasControlChar(value) {
		return invalid(field, "must not contain control characters")
	}
	return nil
}

// validateCommentDoc verifies the per-document invariants for a comment that
// is about to be appended to the sidecar (TASK-STORAGE-SPEC §10):
//   - a comment must have a non-empty body OR Deleted:true (not neither)
//   - if the body is non-empty, it must not force a double-quoted scalar
//   - author, agent and session are single-line and bounded
//
// The provenance fields are checked on the tombstone path too: a tombstone
// carries them like any other document, and an unchecked newline in one would
// break the document stream the same way.
//
// This is a PURE function.
func validateCommentDoc(c Comment) error {
	if !c.Deleted && strings.TrimSpace(c.Body) == "" {
		return invalid("body", "comment must have a non-empty body or deleted:true")
	}
	if v := timestampViolation("created", c.Created); v != nil {
		return v
	}
	for _, f := range []struct{ name, value string }{
		{"author", c.Author},
		{"agent", c.Agent},
		{"session", c.Session},
	} {
		if err := validateActorField(f.name, f.value); err != nil {
			return err
		}
	}
	if !c.Deleted && c.Body != "" {
		if err := validateCommentBody(c.Body); err != nil {
			return err
		}
	}
	return nil
}

// validateReplaces checks that the given replaces ID (if non-empty) names an
// existing **earlier** comment in the stream (TASK-STORAGE-SPEC §4.4/§10).
//
// stream is the raw append-order stream at the point the new document is being
// added — i.e. the pre-append contents of the sidecar. Every document in
// stream is by definition earlier than the document about to be appended, so
// any ID found in stream satisfies the "earlier in the stream" requirement.
// An ID not found in stream is not earlier and is therefore rejected.
//
// This is a PURE function.
func validateReplaces(replacesID string, stream []Comment) error {
	if replacesID == "" {
		return nil
	}
	for _, c := range stream {
		if c.ID == replacesID {
			return nil
		}
	}
	return invalid("replaces", "comment %q does not exist as an earlier comment in the issue's comment stream", replacesID)
}

// Comments returns the resolved effective comment log for an issue: each
// replaces-chain collapsed to its newest document, tombstoned comments omitted.
// The on-disk stream keeps full history; this returns the current view.
// All() / Ready() / List() never read sidecars; Comments() loads it lazily.
func (s *Store) Comments(id string) ([]Comment, error) {
	return scan(s, func() ([]Comment, error) { return s.comments(id) })
}

func (s *Store) comments(id string) ([]Comment, error) {
	// Verify the issue exists first. Existence only: the comment log is a
	// separate sidecar, so the issue body is never looked at.
	if _, err := s.getUnresolved(id); err != nil {
		return nil, err
	}
	stream, err := readCommentStream(s.fs, s.commentsPath(id))
	if err != nil {
		return nil, err
	}
	return resolveComments(stream), nil
}

// migrateInlineComments checks whether the issue .md at issueFilePath still
// contains old-style inline comments in its frontmatter. If it does, it
// appends them to the sidecar and rewrites the issue .md without the
// comments field. This is for a comment write, which does not rewrite the .md
// otherwise; every other write moves the comments in writeFiles.
// The caller must hold the store lock.
//
// issueFilePath is the actual on-disk path to the .md file (hot or closed/).
func (s *Store) migrateInlineComments(issueFilePath string) error {
	data, err := s.fs.ReadFile(issueFilePath)
	if err != nil {
		return err
	}
	iss, legacy, err := unmarshalWithLegacy(data)
	if err != nil {
		return err
	}
	if len(legacy) == 0 {
		return nil // nothing to migrate
	}

	fi, err := s.fs.Stat(issueFilePath)
	if err != nil {
		return err
	}
	if err := s.moveInlineComments(iss.ID, legacy, fi.Mode().Perm()); err != nil {
		return err
	}

	// Rewrite the issue .md to the same path (hot or closed/) without the
	// inline comments field (Marshal now omits it). For closed files this is
	// an internal migration-only rewrite, not a user mutation.
	out, err := Marshal(iss)
	if err != nil {
		return err
	}
	return s.fs.WriteAtomic(issueFilePath, out, 0o644)
}

// moveInlineComments appends the inline comments of the issue id to its sidecar.
// The caller holds the store lock and then writes the .md without them. A new
// sidecar gets perm, the permissions of the .md: the text must not become
// readable to more users because it moves.
func (s *Store) moveInlineComments(id string, legacy []legacyComment, perm iofs.FileMode) error {
	if len(legacy) == 0 {
		return nil
	}
	if _, err := s.fs.Stat(s.commentsPath(id)); vfs.IsNotExist(err) {
		if err := s.fs.MkdirAll(filepath.Dir(s.commentsPath(id)), 0o755); err != nil {
			return fmt.Errorf("comments dir: %w", err)
		}
		if err := s.fs.WriteAtomic(s.commentsPath(id), nil, perm); err != nil {
			return fmt.Errorf("create comment sidecar: %w", err)
		}
	}
	// Append legacy comments to the sidecar, in order.
	//
	// The appends and the .md rewrite of the caller are separately durable and there is
	// no barrier between them, so an interrupted migration — a crash, a full
	// disk — leaves the sidecar written and the .md still carrying the inline
	// list. The next write to this issue migrates again. Both halves
	// must therefore be idempotent: ids come from migratedCommentID rather than
	// newCommentID, and an id the sidecar already holds is skipped instead of
	// appended a second time. Without the skip a retry would grow the sidecar
	// on every attempt; without the derived id the skip could not recognize
	// what the previous attempt wrote.
	sidecarPath := s.commentsPath(id)
	existing, err := readCommentStream(s.fs, sidecarPath)
	if err != nil {
		return err
	}
	migrated := make(map[string]struct{}, len(existing))
	for _, c := range existing {
		migrated[c.ID] = struct{}{}
	}
	for i, lc := range legacy {
		commentID := migratedCommentID(lc, i)
		if _, done := migrated[commentID]; done {
			continue // written by an earlier attempt that did not reach the .md
		}
		created, tsErr := parseTimestamp(lc.Created)
		if tsErr != nil {
			// Use a fallback time if the timestamp is unparseable.
			created = s.now()
		}
		c := Comment{
			ID:      commentID,
			Author:  lc.Author,
			Created: created,
			Body:    sanitizeCommentBody(lc.Body),
		}
		if err := appendCommentDocs(s.fs, sidecarPath, c); err != nil {
			return fmt.Errorf("migrate comment to sidecar: %w", err)
		}
		migrated[commentID] = struct{}{}
	}
	return nil
}

// issueFilePath returns the actual on-disk path for an issue's .md file,
// checking the hot directory first and falling through to closed/.
// Returns ErrNotFound if the issue does not exist in either partition, and for
// a value outside the ID grammar, which is never joined onto a store directory.
func (s *Store) issueFilePath(id string) (string, error) {
	if !validIssueID(id) {
		return "", errNotFound(id)
	}
	hotPath := s.filePath(id)
	if _, err := s.fs.Stat(hotPath); err == nil {
		return hotPath, nil
	}
	closedPath := s.closedFilePath(id)
	if _, err := s.fs.Stat(closedPath); err == nil {
		return closedPath, nil
	}
	return "", errNotFound(id)
}

// prepareCommentMutation verifies the issue exists, migrates any legacy inline
// comments, and returns the issue plus its sidecar path (keyed on iss.ID, not
// the input id). Caller must hold the store lock.
func (s *Store) prepareCommentMutation(id string) (*Issue, string, error) {
	// Unresolved: only iss.ID is used, to key the sidecar. A comment append never
	// rewrites the issue .md (TASK-STORAGE-SPEC §4.4), so the body is not needed
	// — and reading it would make commenting on a large doc cost the whole body.
	iss, err := s.getUnresolved(id)
	if err != nil {
		return nil, "", err
	}
	issPath, err := s.issueFilePath(id)
	if err != nil {
		return nil, "", err
	}
	if err := s.migrateInlineComments(issPath); err != nil {
		return nil, "", fmt.Errorf("migrate inline comments: %w", err)
	}
	return iss, s.commentsPath(iss.ID), nil
}

// requireReplaceTarget verifies commentID names an earlier comment in the
// sidecar stream at sidecarPath. Caller must hold the store lock.
//
// The empty check is not redundant with validateReplaces: that helper answers
// "is this document's optional replaces field valid?", for which empty means
// "this is not a revision" and is correct. Edit and Delete are the opposite
// case — the id is the whole point of the call — so an empty one has to be
// rejected here, or `EditComment(id, "", …)` silently appends a fresh comment
// instead of revising anything.
func (s *Store) requireReplaceTarget(sidecarPath, commentID string) error {
	if commentID == "" {
		return invalid("comment_id", "comment id is required")
	}
	stream, err := readCommentStream(s.fs, sidecarPath)
	if err != nil {
		return err
	}
	return validateReplaces(commentID, stream)
}

// AddComment appends a new comment to the issue sidecar and returns the new
// comment (including its freshly allocated random ID). The issue .md file is
// NOT rewritten (the sidecar is append-only per TASK-STORAGE-SPEC §4.4).
// Comment appends are allowed on closed issues (TASK-STORAGE-SPEC §4.4.6).
//
// by carries the author and, when a coding agent is writing on that author's
// behalf, its slug and session id (§4.4 rule 8). A zero Actor writes none of the three.
func (s *Store) AddComment(id string, by Actor, body string) (*Comment, error) {
	var out *Comment
	err := s.withLock(func() error {
		iss, sidecarPath, err := s.prepareCommentMutation(id)
		if err != nil {
			return err
		}

		body = sanitizeCommentBody(body)
		c := Comment{
			ID:      newCommentID(),
			Author:  by.Name,
			Agent:   by.Agent,
			Session: by.Session,
			Created: s.now(),
			Body:    body,
		}
		if err := validateCommentDoc(c); err != nil {
			return err
		}

		if err := appendCommentDocs(s.fs, sidecarPath, c); err != nil {
			s.logIOError(opCommentAdd, iss.ID, err)
			return err
		}
		out = &c
		return nil
	})
	return out, err
}

// EditComment appends a revision to the issue sidecar with Replaces set to
// commentID, and returns the new effective comment. The issue .md file is NOT
// rewritten (the sidecar is append-only per TASK-STORAGE-SPEC §4.4).
//
// by describes whoever is making this revision, which is not necessarily whoever
// wrote the comment being revised: the revision records its own provenance (§4.4 rule 8).
func (s *Store) EditComment(id, commentID string, by Actor, body string) (*Comment, error) {
	var out *Comment
	err := s.withLock(func() error {
		iss, sidecarPath, err := s.prepareCommentMutation(id)
		if err != nil {
			return err
		}

		if err := s.requireReplaceTarget(sidecarPath, commentID); err != nil {
			return err
		}

		body = sanitizeCommentBody(body)
		c := Comment{
			ID:       newCommentID(),
			Author:   by.Name,
			Agent:    by.Agent,
			Session:  by.Session,
			Created:  s.now(),
			Replaces: commentID,
			Body:     body,
		}
		if err := validateCommentDoc(c); err != nil {
			return err
		}

		if err := appendCommentDocs(s.fs, sidecarPath, c); err != nil {
			s.logIOError(opCommentEdit, iss.ID, err)
			return err
		}
		out = &c
		return nil
	})
	return out, err
}

// DeleteComment appends a tombstone to the issue sidecar with Replaces set to
// commentID and Deleted: true. The issue .md file is NOT rewritten.
//
// by describes whoever is deleting, recorded on the tombstone (§4.4 rule 8).
func (s *Store) DeleteComment(id, commentID string, by Actor) error {
	return s.withLock(func() error {
		iss, sidecarPath, err := s.prepareCommentMutation(id)
		if err != nil {
			return err
		}

		if err := s.requireReplaceTarget(sidecarPath, commentID); err != nil {
			return err
		}

		c := Comment{
			ID:       newCommentID(),
			Author:   by.Name,
			Agent:    by.Agent,
			Session:  by.Session,
			Created:  s.now(),
			Replaces: commentID,
			Deleted:  true,
		}
		if err := validateCommentDoc(c); err != nil {
			return err
		}

		if err := appendCommentDocs(s.fs, sidecarPath, c); err != nil {
			s.logIOError(opCommentDelete, iss.ID, err)
			return err
		}
		return nil
	})
}
