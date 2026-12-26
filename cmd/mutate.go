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
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hk9890/task-manager/sdk/tasks"
)

var updateFlags struct {
	title           string
	description     string
	descriptionFile string
	status          string
	typ             string
	priority        int
	assignee        string
	parent          string
	addLabels       []string
	removeLabels    []string
	setLabels       []string
	clearLabels     bool
}

var updateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update fields on an issue (edges: taskmgr dep add, taskmgr rel add)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		if err := refs.bareFlag(&updateFlags.parent); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		f := cmd.Flags()

		if f.Changed("description") && f.Changed("description-file") {
			return fmt.Errorf("--description and --description-file are mutually exclusive")
		}

		// Detect whether any mutating flag was passed; if none, bail out early to
		// avoid a no-op write that bumps updated and churns the file.
		mutatingFlags := []string{
			"title", "description", "description-file", "status", "type",
			"priority", "assignee", "parent",
			"add-label", "remove-label", "set-labels", "clear-labels",
		}
		anyChanged := false
		for _, name := range mutatingFlags {
			if f.Changed(name) {
				anyChanged = true
				break
			}
		}
		if !anyChanged {
			return fmt.Errorf("no update flags provided; nothing to change")
		}

		in := tasks.UpdateInput{
			AddLabels:    updateFlags.addLabels,
			RemoveLabels: updateFlags.removeLabels,
			ClearLabels:  updateFlags.clearLabels,
		}
		if f.Changed("set-labels") {
			in.SetLabels = updateFlags.setLabels
		}
		if f.Changed("title") {
			in.Title = &updateFlags.title
		}
		if f.Changed("description") {
			in.Description = &updateFlags.description
		}
		if f.Changed("description-file") {
			b, err := readFileOrStdin(updateFlags.descriptionFile)
			if err != nil {
				return err
			}
			body := string(b)
			if strings.TrimSpace(body) == "" {
				return errors.New("--description-file gave an empty body, which would erase the description; to erase it, pass --description ''")
			}
			in.Description = &body
		}
		if f.Changed("status") {
			st := tasks.Status(updateFlags.status)
			in.Status = &st
		}
		if f.Changed("type") {
			t := tasks.Type(updateFlags.typ)
			in.Type = &t
		}
		if f.Changed("priority") {
			p := updateFlags.priority
			in.Priority = &p
		}
		if f.Changed("assignee") {
			in.Assignee = &updateFlags.assignee
		}
		if f.Changed("parent") {
			in.Parent = &updateFlags.parent
		}

		res, err := s.Update(args[0], in)
		if err != nil {
			return mutationError(err)
		}
		return reportResult(s.Name(), res, "Updated")
	},
}

var closeFlags struct {
	reason string
}

var closeCmd = &cobra.Command{
	Use:   "close <id>",
	Short: "Close an issue: stamp close time, move to cold partition",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		res, err := s.Close(args[0], closeFlags.reason)
		if err != nil {
			return mutationError(err)
		}
		return reportResult(s.Name(), res, "Closed")
	},
}

var reopenCmd = &cobra.Command{
	Use:   "reopen <id>",
	Short: "Move a closed issue back to the active set",
	Long: `Move a closed issue back to the active set: clear its closed timestamp and
close_reason, set status to open, and move the file from closed/ back to the
hot directory.

Refused when the issue would close a dependency cycle with open issues. Remove
the dependency of an open issue on it with 'taskmgr dep rm', then reopen.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		res, err := s.Reopen(args[0])
		if err != nil {
			return mutationError(err)
		}
		return reportResult(s.Name(), res, "Reopened")
	},
}

var depCmd = &cobra.Command{
	Use:   "dep",
	Short: "Manage dependencies between issues",
}

var depAddCmd = &cobra.Command{
	Use:   "add <dependent> <blocker>",
	Short: "Record that <dependent> is blocked by <blocker>",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:2]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		if err := s.AddDep(args[0], args[1]); err != nil {
			return err
		}
		if flagJSON {
			return printJSON(edgeResultDTO{Op: opDepAdd, From: args[0], To: args[1]})
		}
		_, _ = fmt.Fprintf(stdout, "%s now blocked by %s\n", issueLink(s.Name(), args[0]), issueLink(s.Name(), args[1]))
		return nil
	},
}

var depRmCmd = &cobra.Command{
	Use:   "rm <dependent> <blocker>",
	Short: "Remove a dependency",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:2]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		if err := s.RemoveDep(args[0], args[1]); err != nil {
			return err
		}
		if flagJSON {
			return printJSON(edgeResultDTO{Op: opDepRemove, From: args[0], To: args[1]})
		}
		_, _ = fmt.Fprintf(stdout, "%s no longer blocked by %s\n", issueLink(s.Name(), args[0]), issueLink(s.Name(), args[1]))
		return nil
	},
}

var relCmd = &cobra.Command{
	Use:   "rel",
	Short: "Manage non-blocking related links between issues",
}

var relAddCmd = &cobra.Command{
	Use:   "add <a> <b>",
	Short: "Relate <a> to <b> (symmetric: the link shows on both)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:2]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		if err := s.AddRelated(args[0], args[1]); err != nil {
			return err
		}
		if flagJSON {
			return printJSON(edgeResultDTO{Op: opRelAdd, From: args[0], To: args[1]})
		}
		_, _ = fmt.Fprintf(stdout, "%s related to %s\n", issueLink(s.Name(), args[0]), issueLink(s.Name(), args[1]))
		return nil
	},
}

var relRmCmd = &cobra.Command{
	Use:   "rm <a> <b>",
	Short: "Remove the related link between <a> and <b> (both sides)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:2]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		if err := s.RemoveRelated(args[0], args[1]); err != nil {
			return err
		}
		if flagJSON {
			return printJSON(edgeResultDTO{Op: opRelRemove, From: args[0], To: args[1]})
		}
		_, _ = fmt.Fprintf(stdout, "%s no longer related to %s\n", issueLink(s.Name(), args[0]), issueLink(s.Name(), args[1]))
		return nil
	},
}

var commentCmd = &cobra.Command{
	Use:     "comment",
	Aliases: []string{"comments"},
	Short:   "Add, list, edit or delete issue comments",
	// requireSubcommand suggests a near miss only within this distance.
	SuggestionsMinimumDistance: 2,
	RunE: func(cmd *cobra.Command, args []string) error {
		// An issue id or an issue link holds a dash; no subcommand does.
		if len(args) == 0 || !strings.Contains(args[0], "-") {
			return requireSubcommand(cmd, args)
		}
		if len(args) > 1 {
			return &usageError{cmd: commentAddCmd, msg: "to add a comment, run 'taskmgr comment add <id> \"<text>\"'"}
		}
		return listComments(args)
	},
}

var commentListCmd = &cobra.Command{
	Use:   "list <id> [more ids...]",
	Short: "Print the comments of one or more issues (the same as show <id> --comments)",
	Args:  cobra.MinimumNArgs(1),
	RunE:  func(_ *cobra.Command, args []string) error { return listComments(args) },
}

func listComments(ids []string) error {
	s, details, err := openDetails(ids)
	if err != nil {
		return err
	}
	if !flagJSON {
		printDetails(s.Name(), details, []string{"comments"})
		return nil
	}
	dtos := make([]issueCommentsDTO, len(details))
	for i, d := range details {
		dtos[i] = issueCommentsDTO{ID: d.ID, Comments: toCommentDTOs(d.Comments)}
	}
	return printJSON(dtos)
}

// Each comment subcommand gets its own flag struct. They shared one, which made
// per-subcommand defaults impossible and coupled three commands through a
// variable none of their code mentions.
var (
	commentAddFlags struct {
		author  string
		agent   string
		session string
		file    string
	}
	commentEditFlags struct {
		author  string
		agent   string
		session string
		file    string
	}
	commentRmFlags struct {
		author  string
		agent   string
		session string
	}
)

// defaultUser returns s, or $USER when s is empty.
func defaultUser(s string) string {
	if s == "" {
		return getenv("USER")
	}
	return s
}

// resolveCommentBody resolves a comment body from --file or a positional
// argument, enforcing mutual exclusion and a non-empty result.
func resolveCommentBody(cmd *cobra.Command, file, arg string, argGiven bool, emptyMsg, missingMsg string) (string, error) {
	if cmd.Flags().Changed("file") && argGiven {
		return "", fmt.Errorf("body argument and --file are mutually exclusive")
	}
	var body string
	switch {
	case file != "":
		b, err := readFileOrStdin(file)
		if err != nil {
			return "", err
		}
		body = string(b)
	case argGiven:
		body = arg
	default:
		return "", errors.New(missingMsg)
	}
	if strings.TrimSpace(body) == "" {
		return "", errors.New(emptyMsg)
	}
	return body, nil
}

var commentAddCmd = &cobra.Command{
	Use:   "add <id> [body]",
	Short: "Append a comment to an issue",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		argGiven := len(args) == 2
		var arg string
		if argGiven {
			arg = args[1]
		}
		body, err := resolveCommentBody(cmd, commentAddFlags.file, arg, argGiven,
			"comment body is empty",
			"provide a comment body as an argument or via --file")
		if err != nil {
			return err
		}
		by, err := resolveActor(cmd, commentAddFlags.author, commentAddFlags.agent, commentAddFlags.session)
		if err != nil {
			return err
		}
		c, err := s.AddComment(args[0], by, body)
		if err != nil {
			return err
		}
		if flagJSON {
			return printJSON(toCommentDTO(*c))
		}
		_, _ = fmt.Fprintf(stdout, "Commented on %s (comment %s)\n", issueLink(s.Name(), args[0]), c.ID)
		return nil
	},
}

var commentEditCmd = &cobra.Command{
	Use:   "edit <id> <comment-id> [body]",
	Short: "Append a revision to an existing comment",
	Args:  cobra.RangeArgs(2, 3),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		argGiven := len(args) == 3
		var arg string
		if argGiven {
			arg = args[2]
		}
		body, err := resolveCommentBody(cmd, commentEditFlags.file, arg, argGiven,
			"comment body is empty; use comment rm to delete",
			"provide a body as an argument or via --file")
		if err != nil {
			return err
		}
		by, err := resolveActor(cmd, commentEditFlags.author, commentEditFlags.agent, commentEditFlags.session)
		if err != nil {
			return err
		}
		c, err := s.EditComment(args[0], args[1], by, body)
		if err != nil {
			return err
		}
		if flagJSON {
			return printJSON(toCommentDTO(*c))
		}
		_, _ = fmt.Fprintf(stdout, "Edited comment %s on %s (new revision %s)\n", args[1], issueLink(s.Name(), args[0]), c.ID)
		return nil
	},
}

var commentRmCmd = &cobra.Command{
	Use:   "rm <id> <comment-id>",
	Short: "Delete a comment (append a tombstone; idempotent)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var refs issueRefs
		if err := refs.bare(args[:1]); err != nil {
			return err
		}
		s, err := refs.open()
		if err != nil {
			return err
		}
		by, err := resolveActor(cmd, commentRmFlags.author, commentRmFlags.agent, commentRmFlags.session)
		if err != nil {
			return err
		}
		if err := s.DeleteComment(args[0], args[1], by); err != nil {
			return err
		}
		if flagJSON {
			return printJSON(commentDeleteDTO{Op: opCommentDelete, IssueID: args[0], CommentID: args[1]})
		}
		_, _ = fmt.Fprintf(stdout, "Deleted comment %s from %s\n", args[1], issueLink(s.Name(), args[0]))
		return nil
	},
}

// reportResult prints a successful gated mutation, surfacing hook hints and
// post-hook warnings (HOOK-SPEC §6.2). With --json the issue carries "hints" and
// "warnings"; in text mode they print as notes on stderr so stdout stays clean.
func reportResult(store string, res *tasks.MutationResult, verb string) error {
	if flagJSON {
		return printJSON(mutationDTO{
			issueDTO: toIssueDTO(store, res.Issue),
			Hints:    res.Hints,
			Warnings: res.Warnings,
		})
	}
	_, _ = fmt.Fprintf(stdout, "%s %s\n", verb, issueLink(store, res.Issue.ID))
	printNotes(res.Hints, res.Warnings)
	return nil
}

// printNotes writes hints and warnings to stderr as advisory notes, so stdout
// holds only the result.
func printNotes(hints, warnings []string) {
	for _, h := range hints {
		_, _ = fmt.Fprintln(stderr, "hint: "+h)
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintln(stderr, "warning: "+w)
	}
}

// mutationError renders a mutation error. A pre-hook denial becomes a structured
// hook_denied object on stdout in --json mode (HOOK-SPEC §6.2) and exits 1
// without the duplicate stderr line; any other error propagates unchanged (the
// root prints "taskmgr: …" and exits 1). In human mode the hints of the hooks
// that allowed before the denial print first.
func mutationError(err error) error {
	var de *tasks.HookDeniedError
	if !errors.As(err, &de) {
		return err
	}
	if !flagJSON {
		printNotes(de.Hints, nil)
		return err
	}
	dto := hookDeniedDTO{
		Error:   "hook_denied",
		Event:   de.Event,
		Hook:    de.Hook,
		IssueID: de.IssueID,
		Exit:    de.Exit,
		Reason:  de.Reason,
		Hints:   de.Hints,
	}
	var be *tasks.BatchEntryError
	if errors.As(err, &be) {
		dto.IssueID, dto.Entry, dto.Ref = "", be.Index+1, be.Ref
	}
	_ = printJSON(dto)
	return silentError{err}
}

func init() {
	uf := updateCmd.Flags()
	uf.StringVar(&updateFlags.title, "title", "", "new title")
	uf.StringVar(&updateFlags.description, "description", "", "new description")
	uf.StringVar(&updateFlags.descriptionFile, "description-file", "", `read description from a file ("-" for stdin)`)
	uf.StringVar(&updateFlags.status, "status", "", "new status (open|in_progress|blocked|deferred|closed)")
	uf.StringVar(&updateFlags.typ, "type", "", "new type")
	uf.IntVar(&updateFlags.priority, "priority", 0, "new priority 0..4")
	uf.StringVar(&updateFlags.assignee, "assignee", "", "new assignee")
	uf.StringVar(&updateFlags.parent, "parent", "", "new parent issue ID")
	listVar(uf, &updateFlags.addLabels, "add-label", "add a label (repeatable)")
	listVar(uf, &updateFlags.removeLabels, "remove-label", "remove a label (repeatable)")
	listVar(uf, &updateFlags.setLabels, "set-labels", "replace the label set")
	uf.BoolVar(&updateFlags.clearLabels, "clear-labels", false, "remove all labels")

	closeCmd.Flags().StringVar(&closeFlags.reason, "reason", "", "reason for closing")

	rootCmd.AddCommand(reopenCmd)

	depCmd.AddCommand(depAddCmd, depRmCmd)
	relCmd.AddCommand(relAddCmd, relRmCmd)

	commentAddCmd.Flags().StringVar(&commentAddFlags.author, "author", "", "comment author (default: $USER)")
	addActorFlags(commentAddCmd, &commentAddFlags.agent, &commentAddFlags.session)
	commentAddCmd.Flags().StringVar(&commentAddFlags.file, "file", "", `read body from a file ("-" for stdin)`)

	commentEditCmd.Flags().StringVar(&commentEditFlags.author, "author", "", "comment author (default: $USER)")
	addActorFlags(commentEditCmd, &commentEditFlags.agent, &commentEditFlags.session)
	commentEditCmd.Flags().StringVar(&commentEditFlags.file, "file", "", `read body from a file ("-" for stdin)`)

	commentRmCmd.Flags().StringVar(&commentRmFlags.author, "author", "", "comment author for tombstone (default: $USER)")
	addActorFlags(commentRmCmd, &commentRmFlags.agent, &commentRmFlags.session)

	commentCmd.AddCommand(commentAddCmd, commentListCmd, commentEditCmd, commentRmCmd)

	rootCmd.AddCommand(updateCmd, closeCmd, depCmd, relCmd, commentCmd)
}
