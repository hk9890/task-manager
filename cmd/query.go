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

// filterFlags holds the flag values for list/search commands. -q/--query takes a
// filter expression (QUERY-SPEC.md), and the field flags (--status, --type,
// --label, --parent) are shorthand that fieldTerms compiles into it; search also
// AND-joins its positional words as a text clause. The --all flag maps to Filter.IncludeClosed. --link prints
// the query's link instead of running it.
type filterFlags struct {
	query   string // filter expression (-q/--query); closed-scope auto-detected
	all     bool   // include closed issues (reads the cold partition)
	sort    string
	reverse bool
	limit   int // maximum number of results (0 = all)
	link    bool

	statuses []string
	types    []string
	labels   []string
	parents  []string
}

// queryFlagNames are the flags that give the query, which a query link
// argument gives instead.
var queryFlagNames = append([]string{"query", "all", "sort", "reverse", "limit"}, fieldFlagNames...)

// fieldFlagNames are the flags that select on one field.
var fieldFlagNames = []string{"status", "type", "label", "parent"}

func addFilterFlags(cmd *cobra.Command, ff *filterFlags) {
	f := cmd.Flags()
	f.StringVarP(&ff.query, "query", "q", "", `filter expression, e.g. 'status == "open" && priority <= 1' or 'ready && priority <= 2' (see 'taskmgr guide'); closed-scope auto-detected`)
	// --all reads the cold partition (closed/) in addition to the hot set. When a
	// closed-referencing -q expression is used, --all is not needed but harmless.
	f.StringArrayVar(&ff.statuses, "status", nil, "only this status (open|in_progress|blocked|deferred|closed; repeatable or comma-separated: any of them)")
	f.StringArrayVar(&ff.types, "type", nil, "only this type (task|bug|feature|epic|chore|doc; repeatable or comma-separated: any of them)")
	f.StringArrayVar(&ff.labels, "label", nil, "only with this label (repeatable or comma-separated: all of them)")
	f.StringArrayVar(&ff.parents, "parent", nil, "only the children of this one issue ID")
	f.BoolVar(&ff.all, "all", false, "include closed issues (reads the cold partition)")
	f.StringVar(&ff.sort, "sort", "", "sort by: work|id|priority|created|updated|closed (default: work = priority, then oldest)")
	f.BoolVar(&ff.reverse, "reverse", false, "reverse sort order")
	f.IntVar(&ff.limit, "limit", 0, "maximum number of results (0 = all)")
	f.BoolVar(&ff.link, "link", false, "print the query's taskmgr://<store>/query link instead of running it")
}

// fieldTerms is the filter expression the field flags stand for, "" when none is
// given. An empty value is refused: --label "$UNSET" would otherwise list every
// issue.
func (ff *filterFlags) fieldTerms(cmd *cobra.Command) (string, error) {
	var terms []string
	for _, f := range []struct {
		name, join string
		values     []string
	}{
		{"status", " || ", ff.statuses},
		{"type", " || ", ff.types},
		{"label", " && ", ff.labels},
		{"parent", "", ff.parents},
	} {
		if !cmd.Flags().Changed(f.name) {
			continue
		}
		var values []string
		for _, v := range f.values {
			values = append(values, strings.Split(strings.ReplaceAll(strings.TrimRight(v, "\r\n"), "\n", ","), ",")...)
		}
		if f.name == "parent" && len(values) > 1 {
			return "", &usageError{cmd: cmd, msg: "--parent takes one issue ID"}
		}
		var atoms []string
		for _, v := range values {
			if v = strings.TrimSpace(v); v == "" {
				return "", &usageError{cmd: cmd, msg: fmt.Sprintf("--%s needs a value", f.name)}
			}
			atoms = append(atoms, f.name+" == "+tasks.QuoteQueryValue(v))
		}
		term := strings.Join(atoms, f.join)
		if len(atoms) > 1 {
			term = "(" + term + ")"
		}
		terms = append(terms, term)
	}
	return strings.Join(terms, " && "), nil
}

func (ff *filterFlags) build(cmd *cobra.Command) (tasks.Filter, error) {
	expr, err := ff.fieldTerms(cmd)
	if err != nil {
		return tasks.Filter{}, err
	}
	switch {
	case expr == "":
		expr = ff.query
	case strings.TrimSpace(ff.query) != "":
		expr = "(" + ff.query + ") && " + expr
	}
	sortField, err := tasks.ParseSortField(ff.sort)
	if err != nil {
		return tasks.Filter{}, fmt.Errorf("invalid --sort value %q: must be one of work, id, priority, created, updated, closed", ff.sort)
	}
	return tasks.Filter{
		Expr:          expr,
		IncludeClosed: ff.all,
		Sort:          sortField,
		Reverse:       ff.reverse,
		Limit:         ff.limit,
	}, nil
}

func runList(cmd *cobra.Command, ff *filterFlags, args []string) error {
	if ff.link && flagJSON {
		return errors.New("--link prints a link, not JSON: leave out --json")
	}
	s, f, err := listQuery(cmd, ff, args)
	if err != nil {
		return err
	}
	if ff.link {
		return printQueryLink(s.Name(), f)
	}
	issues, err := s.List(f)
	if err != nil {
		return err
	}
	return emitIssues(s.Name(), issues)
}

// listQuery is the store and the query a list runs: those its query link
// argument names (CLI-SPEC "Links"), else the query its flags give, on the store
// the flags and the directory resolve.
func listQuery(cmd *cobra.Command, ff *filterFlags, args []string) (*tasks.Store, tasks.Filter, error) {
	var refs issueRefs
	if len(args) == 0 {
		if err := refs.bare(ff.parents); err != nil {
			return nil, tasks.Filter{}, err
		}
		f, err := ff.build(cmd)
		if err != nil {
			return nil, tasks.Filter{}, err
		}
		s, err := refs.open()
		return s, f, err
	}
	for _, name := range queryFlagNames {
		if cmd.Flags().Changed(name) {
			return nil, tasks.Filter{}, fmt.Errorf("--%s and the query link both give the query: give one of them", name)
		}
	}
	if n := len(tasks.LinkScheme); len(args[0]) < n || !strings.EqualFold(args[0][:n], tasks.LinkScheme) {
		return nil, tasks.Filter{}, &usageError{cmd: cmd, msg: fmt.Sprintf("%q is not a query link; a filter expression goes to -q", args[0])}
	}
	l, err := tasks.ParseLink(args[0])
	if err != nil {
		return nil, tasks.Filter{}, err
	}
	if l.Kind != tasks.LinkQuery {
		return nil, tasks.Filter{}, fmt.Errorf("%q is not a query link: list takes a query link", args[0])
	}
	f, err := l.Filter()
	if err != nil {
		return nil, tasks.Filter{}, err
	}
	refs.link = l
	s, err := refs.open()
	return s, f, err
}

// printQueryLink prints the link of f on store, in its one written form. The
// link is read back first, so a query it cannot carry fails here and not in
// the reader that is handed the link.
func printQueryLink(store string, f tasks.Filter) error {
	if store == "" {
		return errors.New("--link: this store is local, and a link names a central store by its registry name")
	}
	l, err := tasks.ParseLink(tasks.QueryLink(store, f).String())
	if err != nil {
		var pe *tasks.ParseError
		if errors.As(err, &pe) {
			return pe
		}
		return err
	}
	_, err = fmt.Fprintln(stdout, l)
	return err
}

func emitIssues(store string, issues []*tasks.Issue) error {
	if flagJSON {
		out := make([]issueDTO, len(issues))
		for i, iss := range issues {
			out[i] = toIssueDTO(store, iss)
		}
		return printJSON(out)
	}
	printIssueTable(store, issues)
	return nil
}

var listFlags filterFlags

var listCmd = &cobra.Command{
	Use:   "list [<query link>]",
	Short: "List issues (open by default), or what a taskmgr://<store>/query link selects",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runList(cmd, &listFlags, args)
	},
}

var searchFlags filterFlags

var searchCmd = &cobra.Command{
	Use:   "search <text> [more words...]",
	Short: "Search issues by text (ID, title, description); every word must match (AND)",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// Build the shared AND-of-words search expression (tasks.SearchExpr) so the
		// CLI and any SDK/UI caller search identically; combine with -q if given.
		textExpr := tasks.SearchExpr(strings.Join(args, " "))
		switch {
		case textExpr == "":
			// Whitespace-only query: no text constraint; leave any -q as-is.
		case searchFlags.query != "":
			// -q is an opaque, freeform filter expression, which no Criteria can hold,
			// so it is joined as a string, as build joins the field flags to it
			// (SDK-SPEC §3 allows both). Parenthesize the user's expression so any
			// internal `||` is protected under the `&&`:
			// `(<user -q>) && text ~ "a" && text ~ "b"`.
			searchFlags.query = "(" + searchFlags.query + ") && " + textExpr
		default:
			searchFlags.query = textExpr
		}
		return runList(cmd, &searchFlags, nil)
	},
}

var readyFlags struct {
	limit int
}

var readyCmd = &cobra.Command{
	Use:   "ready",
	Short: "List issues ready to work (open, no open blockers)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		// The limit goes through the engine, as it does for `list` and `search`,
		// rather than being applied by slicing the result here. That leaves one
		// implementation of limiting for every list-shaped command, and it puts
		// this command on the `ready` query predicate — which is required to
		// agree with Store.Ready anyway (they share isReady in ready.go), and
		// now shares the call as well. The ordering is unchanged: Filter.Sort is
		// empty, whose default is the same priority-then-age order Ready uses.
		issues, err := s.List(tasks.Filter{Expr: "ready", Limit: readyFlags.limit})
		if err != nil {
			return err
		}
		return emitIssues(s.Name(), issues)
	},
}

type blockedDTO struct {
	issueDTO
	BlockedBy []refDTO `json:"blocked_by_refs"`
}

var blockedCmd = &cobra.Command{
	Use:   "blocked",
	Short: "List blocked issues and what blocks them",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		blocked, err := s.Blocked()
		if err != nil {
			return err
		}
		if flagJSON {
			out := make([]blockedDTO, len(blocked))
			for i, b := range blocked {
				refs := make([]refDTO, len(b.BlockedBy))
				for j, r := range b.BlockedBy {
					refs[j] = toRefDTO(r)
				}
				out[i] = blockedDTO{issueDTO: toIssueDTO(s.Name(), b.Issue), BlockedBy: refs}
			}
			return printJSON(out)
		}
		if len(blocked) == 0 {
			_, _ = fmt.Fprintln(stdout, "(none)")
			return nil
		}
		for _, b := range blocked {
			_, _ = fmt.Fprintf(stdout, "%s  %s  P%d  %s\n", issueLink(s.Name(), b.Issue.ID), b.Issue.Status, b.Issue.Priority, b.Issue.Title)
			for _, r := range b.BlockedBy {
				_, _ = fmt.Fprintf(stdout, "  ↳ %s  %s  %s\n", issueLink(s.Name(), r.ID), r.Status, r.Title)
			}
		}
		return nil
	},
}

var labelsCmd = &cobra.Command{
	Use:   "labels",
	Short: "List labels in use",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		labels, err := s.Labels()
		if err != nil {
			return err
		}
		if flagJSON {
			return printJSON(labels)
		}
		for _, l := range labels {
			_, _ = fmt.Fprintln(stdout, l)
		}
		return nil
	},
}

var statusesCmd = &cobra.Command{
	Use:   "statuses",
	Short: "List valid statuses",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		out := make([]string, len(tasks.Statuses))
		for i, s := range tasks.Statuses {
			out[i] = string(s)
		}
		if flagJSON {
			return printJSON(out)
		}
		for _, s := range out {
			_, _ = fmt.Fprintln(stdout, s)
		}
		return nil
	},
}

var typesCmd = &cobra.Command{
	Use:   "types",
	Short: "List valid issue types",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		out := make([]string, len(tasks.Types))
		for i, t := range tasks.Types {
			out[i] = string(t)
		}
		if flagJSON {
			return printJSON(out)
		}
		for _, t := range out {
			_, _ = fmt.Fprintln(stdout, t)
		}
		return nil
	},
}

func init() {
	addFilterFlags(listCmd, &listFlags)
	addFilterFlags(searchCmd, &searchFlags)
	readyCmd.Flags().IntVar(&readyFlags.limit, "limit", 0, "maximum number of results (0 = all)")
	rootCmd.AddCommand(listCmd, searchCmd, readyCmd, blockedCmd, labelsCmd, statusesCmd, typesCmd)
}
