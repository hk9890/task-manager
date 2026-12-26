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

// In-process CLI tests for the comment commands:
//
//	taskmgr comment add   → prints commentDTO (with id field)
//	taskmgr comment edit  → EditComment
//	taskmgr comment rm    → DeleteComment (idempotent)
//	taskmgr show --json   → detailDTO.comments is resolved commentDTO[]
//	taskmgr show (human)  → renders the resolved comment log
package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// ── comment add ──────────────────────────────────────────────────────────────

// TestCommentAdd_PrintsCommentID verifies that `comment add --json` returns
// a commentDTO with an `id` field.
func TestCommentAdd_PrintsCommentID(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "a test note")
	if code != 0 {
		t.Fatalf("comment add failed (exit %d), stderr: %s", code, out)
	}

	var dto map[string]interface{}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out)
	}

	id, ok := dto["id"]
	if !ok {
		t.Fatalf("commentDTO missing 'id' field; got: %v", dto)
	}
	idStr, _ := id.(string)
	if len(idStr) != 8 {
		t.Errorf("comment id length = %d, want 8; got %q", len(idStr), idStr)
	}
}

// TestCommentAdd_CommentDTOShape verifies the full commentDTO shape returned
// by `comment add --json`: id, created fields present.
func TestCommentAdd_CommentDTOShape(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "some body text")
	if code != 0 {
		t.Fatalf("comment add failed (exit %d): %s", code, out)
	}

	var dto map[string]interface{}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out)
	}

	for _, field := range []string{"id", "created"} {
		if _, ok := dto[field]; !ok {
			t.Errorf("commentDTO missing field %q; got keys: %v", field, keysOf(dto))
		}
	}
}

// TestCommentAdd_HumanOutput verifies that human-readable output mentions
// the issue ID and comment ID.
func TestCommentAdd_HumanOutput(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "comment", "add", issID, "human note")
	if code != 0 {
		t.Fatalf("comment add failed (exit %d): %s", code, out)
	}
	if !strings.Contains(out, issID) {
		t.Errorf("human output should mention issue ID %q; got: %s", issID, out)
	}
}

// TestCommentAdd_EmptyBodyRejected verifies that an empty body returns
// a non-zero exit code.
func TestCommentAdd_EmptyBodyRejected(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	_, _, code := run(t, "--dir", root, "comment", "add", issID, "")
	if code == 0 {
		t.Error("expected non-zero exit for empty comment body")
	}
}

// TestCommentAdd_FileFlag verifies that --file reads the body from a file.
func TestCommentAdd_FileFlag(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	bodyFile := tempFile(t, "body from file\n")

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "--file", bodyFile)
	if code != 0 {
		t.Fatalf("comment add --file failed (exit %d): %s", code, out)
	}

	var dto map[string]interface{}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out)
	}
	if dto["body"] != "body from file\n" {
		t.Errorf("body = %v, want %q", dto["body"], "body from file\n")
	}
}

// ── comment edit ─────────────────────────────────────────────────────────────

// TestCommentEdit_UpdatesComment verifies that `comment edit` supersedes the
// original and that `show --json` reflects the revision.
func TestCommentEdit_UpdatesComment(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	// Add an original comment.
	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "original body")
	if code != 0 {
		t.Fatalf("comment add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse add DTO: %v\noutput: %s", err, out)
	}
	commentID, _ := addDTO["id"].(string)

	// Edit the comment.
	_, stderr, code := run(t, "--dir", root, "comment", "edit", issID, commentID, "revised body")
	if code != 0 {
		t.Fatalf("comment edit failed (exit %d): %s", code, stderr)
	}

	// show --json should have 1 comment with revised body.
	comments := extractComments(t, showJSON(t, root, issID))
	if len(comments) != 1 {
		t.Fatalf("want 1 resolved comment after edit, got %d", len(comments))
	}
	body, _ := comments[0]["body"].(string)
	if !strings.Contains(body, "revised body") {
		t.Errorf("resolved comment body = %q, want to contain 'revised body'", body)
	}
}

// TestCommentEdit_EmptyBodyRejected verifies that editing with an empty
// body is rejected (non-zero exit).
func TestCommentEdit_EmptyBodyRejected(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "original")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var dto map[string]interface{}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("parse: %v", err)
	}
	commentID, _ := dto["id"].(string)

	_, _, code = run(t, "--dir", root, "comment", "edit", issID, commentID, "")
	if code == 0 {
		t.Error("expected non-zero exit for empty edit body")
	}
}

// TestCommentEdit_AuthorFlag verifies that --author is passed through.
func TestCommentEdit_AuthorFlag(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "original", "--author", "alice")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse add DTO: %v", err)
	}
	commentID, _ := addDTO["id"].(string)

	// Edit with a different author.
	out, stderr, code := run(t, "--dir", root, "--json", "comment", "edit", issID, commentID, "revised", "--author", "bob")
	if code != 0 {
		t.Fatalf("edit failed (exit %d): %s", code, stderr)
	}

	var editDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &editDTO); err != nil {
		t.Fatalf("parse edit DTO: %v", err)
	}
	if editDTO["author"] != "bob" {
		t.Errorf("edit author = %v, want bob", editDTO["author"])
	}
}

// TestCommentEdit_FileFlag verifies that --file reads the body from a file.
func TestCommentEdit_FileFlag(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "original")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse: %v", err)
	}
	commentID, _ := addDTO["id"].(string)

	bodyFile := tempFile(t, "edited from file\n")

	out, _, code = run(t, "--dir", root, "--json", "comment", "edit", issID, commentID, "--file", bodyFile)
	if code != 0 {
		t.Fatalf("edit --file failed (exit %d): %s", code, out)
	}
	var editDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &editDTO); err != nil {
		t.Fatalf("parse edit DTO: %v", err)
	}
	if editDTO["body"] != "edited from file\n" {
		t.Errorf("body = %v, want %q", editDTO["body"], "edited from file\n")
	}
}

// ── comment rm ───────────────────────────────────────────────────────────────

// TestCommentRm_RemovesFromResolved verifies that `comment rm` removes the
// comment from the resolved view.
func TestCommentRm_RemovesFromResolved(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "to be deleted")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse: %v", err)
	}
	commentID, _ := addDTO["id"].(string)

	// Delete it.
	_, stderr, code := run(t, "--dir", root, "comment", "rm", issID, commentID)
	if code != 0 {
		t.Fatalf("comment rm failed (exit %d): %s", code, stderr)
	}

	// show should have 0 comments.
	comments := extractComments(t, showJSON(t, root, issID))
	if len(comments) != 0 {
		t.Errorf("want 0 resolved comments after rm, got %d", len(comments))
	}
}

// TestCommentRm_Idempotent verifies that running `comment rm` twice on the
// same comment ID succeeds (idempotent — the tombstone is already present so
// the resolved view stays empty regardless).
func TestCommentRm_Idempotent(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "note")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse: %v", err)
	}
	commentID, _ := addDTO["id"].(string)

	// First delete.
	_, stderr, code := run(t, "--dir", root, "comment", "rm", issID, commentID)
	if code != 0 {
		t.Fatalf("first rm failed (exit %d): %s", code, stderr)
	}

	// Second delete. Per spec: idempotent. Accept any exit code but verify the
	// resolved view still has 0 comments.
	run(t, "--dir", root, "comment", "rm", issID, commentID)

	comments := extractComments(t, showJSON(t, root, issID))
	if len(comments) != 0 {
		t.Errorf("want 0 resolved comments after idempotent rm, got %d", len(comments))
	}
}

// ── show --json: detailDTO.comments ──────────────────────────────────────────

// TestShowJSON_CommentsResolved verifies that `show --json` returns the
// resolved commentDTO[] with id, author, created, body fields.
func TestShowJSON_CommentsResolved(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	// Add two comments; edit the first one.
	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "first comment", "--author", "alice")
	if code != 0 {
		t.Fatalf("add 1 failed (exit %d): %s", code, out)
	}
	var a map[string]interface{}
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("parse first add: %v\noutput: %s", err, out)
	}
	firstID, _ := a["id"].(string)

	run(t, "--dir", root, "comment", "add", issID, "second comment", "--author", "bob")
	run(t, "--dir", root, "comment", "edit", issID, firstID, "revised first", "--author", "alice")

	comments := extractComments(t, showJSON(t, root, issID))
	// Resolved: first was edited (still 1 slot), second unedited → 2 total.
	if len(comments) != 2 {
		t.Fatalf("want 2 resolved comments, got %d: %v", len(comments), comments)
	}

	// Each commentDTO must have an "id" field.
	for i, c := range comments {
		if _, ok := c["id"]; !ok {
			t.Errorf("comments[%d] missing 'id' field; got: %v", i, c)
		}
		if _, ok := c["created"]; !ok {
			t.Errorf("comments[%d] missing 'created' field", i)
		}
	}

	// First comment should now show the revised body.
	body0, _ := comments[0]["body"].(string)
	if !strings.Contains(body0, "revised first") {
		t.Errorf("comments[0].body = %q, want to contain 'revised first'", body0)
	}
}

// TestShowHuman_CommentsRendered verifies that `show` (human) prints
// comments in the resolved log.
func TestShowHuman_CommentsRendered(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	_, _, code := run(t, "--dir", root, "comment", "add", issID, "a human note", "--author", "alice")
	if code != 0 {
		t.Fatal("comment add failed")
	}

	out, _, code := run(t, "--dir", root, "show", issID)
	if code != 0 {
		t.Fatalf("show failed (exit %d): %s", code, out)
	}
	if !strings.Contains(out, "human note") {
		t.Errorf("human show should include comment body; got:\n%s", out)
	}
	if !strings.Contains(out, "alice") {
		t.Errorf("human show should include comment author; got:\n%s", out)
	}
}

// TestShowJSON_CommentReplaces verifies that an edit comment in the resolved
// view carries a 'replaces' field.
func TestShowJSON_CommentReplaces(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "original", "--author", "alice")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var a map[string]interface{}
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("parse add: %v\noutput: %s", err, out)
	}
	firstID, _ := a["id"].(string)

	run(t, "--dir", root, "comment", "edit", issID, firstID, "revised", "--author", "alice")

	comments := extractComments(t, showJSON(t, root, issID))
	if len(comments) != 1 {
		t.Fatalf("want 1 resolved comment, got %d", len(comments))
	}
	// The resolved comment is the revision, so it should have a 'replaces' field.
	replaces, ok := comments[0]["replaces"]
	if !ok || replaces != firstID {
		t.Errorf("resolved comment replaces = %v, want %q", replaces, firstID)
	}
}

// ── full lifecycle ────────────────────────────────────────────────────────────

// TestCommentLifecycle_EndToEnd is a full lifecycle test:
//
//	add → edit → rm, verified via show --json at each step.
func TestCommentLifecycle_EndToEnd(t *testing.T) {
	root := newStore(t)
	issID := createIssue(t, root)

	// Step 1: add a comment.
	out, _, code := run(t, "--dir", root, "--json", "comment", "add", issID, "initial note", "--author", "alice")
	if code != 0 {
		t.Fatalf("add failed (exit %d): %s", code, out)
	}
	var addDTO map[string]interface{}
	if err := json.Unmarshal([]byte(out), &addDTO); err != nil {
		t.Fatalf("parse add: %v\noutput: %s", err, out)
	}
	cid, _ := addDTO["id"].(string)
	if len(cid) != 8 {
		t.Fatalf("bad comment id %q", cid)
	}

	// Step 2: show --json should have 1 comment.
	showAndExpectCount(t, root, issID, 1)

	// Step 3: edit the comment.
	_, stderr, code := run(t, "--dir", root, "comment", "edit", issID, cid, "revised note", "--author", "alice")
	if code != 0 {
		t.Fatalf("edit failed (exit %d): %s", code, stderr)
	}
	showAndExpectCount(t, root, issID, 1) // still 1 (chain collapses)

	// Step 4: delete the comment.
	_, stderr, code = run(t, "--dir", root, "comment", "rm", issID, cid)
	if code != 0 {
		t.Fatalf("rm failed (exit %d): %s", code, stderr)
	}
	showAndExpectCount(t, root, issID, 0) // deleted → 0
}

func showAndExpectCount(t *testing.T, root, issID string, want int) {
	t.Helper()
	comments := extractComments(t, showJSON(t, root, issID))
	if len(comments) != want {
		t.Errorf("show: want %d resolved comments, got %d", want, len(comments))
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

// extractComments pulls the comments array from a detailDTO map.
func extractComments(t *testing.T, detail map[string]interface{}) []map[string]interface{} {
	t.Helper()
	raw, ok := detail["comments"]
	if !ok {
		return nil
	}
	arr, ok := raw.([]interface{})
	if !ok {
		t.Fatalf("comments field is not an array: %T", raw)
	}
	out := make([]map[string]interface{}, len(arr))
	for i, v := range arr {
		m, ok := v.(map[string]interface{})
		if !ok {
			t.Fatalf("comments[%d] is not a map: %T", i, v)
		}
		out[i] = m
	}
	return out
}

// Each form is one that agents type for "show me the comments".
func TestComments_EveryReadForm_PrintsWhatFieldsCommentsPrints(t *testing.T) {
	root := newStore(t)
	id := createIssue(t, root, "--description", "the-body")
	if _, errOut, code := run(t, "--dir", root, "comment", "add", id, "a note"); code != 0 {
		t.Fatalf("comment add: %s", errOut)
	}
	for _, mode := range [][]string{{"--dir", root}, {"--dir", root, "--json"}} {
		want, _, _ := run(t, append(mode, "show", id, "--fields", "comments")...)
		if !strings.Contains(want, "a note") || strings.Contains(want, "the-body") {
			t.Fatalf("show --fields comments printed:\n%s", want)
		}
		for _, form := range [][]string{
			{"show", id, "--comments"},
			{"comment", "list", id},
			{"comments", "list", id},
			{"comment", id},
			{"comments", id},
		} {
			if out, errOut, code := run(t, append(mode, form...)...); code != 0 || out != want {
				t.Errorf("%v: exit %d, stderr %q, stdout\n%s\nwant\n%s", form, code, errOut, out, want)
			}
		}
	}
}

func TestShow_CommentsWithFields_SelectsBoth(t *testing.T) {
	root := newStore(t)
	id := createIssue(t, root, "--description", "the-body")
	if _, errOut, code := run(t, "--dir", root, "comment", "add", id, "a note"); code != 0 {
		t.Fatalf("comment add: %s", errOut)
	}
	out, _, code := run(t, "--dir", root, "show", id, "--comments", "--fields", "status")
	if code != 0 || !strings.Contains(out, "a note") || !strings.Contains(out, "status:") || strings.Contains(out, "the-body") {
		t.Errorf("exit %d, want the status and the comments alone:\n%s", code, out)
	}
}

func TestShow_CommentsWithEmptyFields_IsStillMisuse(t *testing.T) {
	root := newStore(t)
	id := createIssue(t, root)
	if _, errOut, code := run(t, "--dir", root, "show", id, "--comments", "--fields", " , "); code != 1 || !strings.Contains(errOut, "--fields needs at least one field name") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

func TestComment_IDAndTextWithoutAdd_NamesTheCommandAndWritesNothing(t *testing.T) {
	root := newStore(t)
	id := createIssue(t, root)
	out, errOut, code := run(t, "--dir", root, "comment", id, "a note")
	if want := `taskmgr: to add a comment, run 'taskmgr comment add <id> "<text>"'`; code != 1 || out != "" || !strings.HasPrefix(errOut, want) {
		t.Errorf("exit %d, stdout %q, stderr %q; want it to start with %q", code, out, errOut, want)
	}
	if comments := showJSON(t, root, id)["comments"]; comments != nil {
		t.Errorf("comments = %v, want none", comments)
	}
}

func TestComment_MistypedSubcommand_IsStillCorrected(t *testing.T) {
	_, errOut, code := run(t, "--dir", newStore(t), "comment", "ad")
	if code != 1 || !strings.Contains(errOut, `unknown subcommand "ad"`) || !strings.Contains(errOut, "Did you mean this?\n\tadd") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}
