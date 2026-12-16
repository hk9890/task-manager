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

package tasks_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// L1: the link grammar of CLI-SPEC "Links", with no store at all.

func TestParseLink_ReadsAnIssueLink(t *testing.T) {
	want := tasks.Link{Store: "task-manager", Kind: tasks.LinkIssue, ID: "taskmana-4x2kd4"}
	for _, s := range []string{
		"taskmgr://task-manager/issue/taskmana-4x2kd4",
		"TASKMGR://task-manager/issue/taskmana-4x2kd4",  // a launcher may upper-case the scheme
		"taskmgr://task-manager/issue/taskmana-4x2kd4/", // or add a trailing slash
	} {
		got, err := tasks.ParseLink(s)
		if err != nil {
			t.Errorf("ParseLink(%q): %v", s, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLink(%q) = %+v, want %+v", s, got, want)
		}
	}
}

func TestLink_StringRoundTrips(t *testing.T) {
	l := tasks.Link{Store: "My.Store_1", Kind: tasks.LinkIssue, ID: "abc-y9gcem"}
	if got := l.String(); got != "taskmgr://My.Store_1/issue/abc-y9gcem" {
		t.Fatalf("String() = %q", got)
	}
	back, err := tasks.ParseLink(l.String())
	if err != nil || back != l {
		t.Errorf("ParseLink(String()) = %+v, %v; want %+v", back, err, l)
	}
}

func TestParseLink_RefusesWhatIsNotAnIssueLink(t *testing.T) {
	for _, s := range []string{
		"",
		"abc-y9gcem",
		"taskmgr:abc-y9gcem",
		"taskmgr://",
		"taskmgr://abc-y9gcem",                      // the old form without a store
		"taskmgr://store/abc-y9gcem",                // no kind
		"taskmgr://store/issue/",                    // no id
		"taskmgr://store/issue/abc-y9gcem/extra",    // a segment too many
		"taskmgr://store/issue/abc-y9gcem?x=1",      // an issue link takes no query
		"taskmgr://store/search?q=x",                // a kind this version does not know
		"taskmgr://store/Issue/abc-y9gcem",          // kinds match exactly
		"taskmgr://-store/issue/abc-y9gcem",         // an invalid store name
		"taskmgr://store/issue/ABC-Y9GCEM",          // an invalid issue ID
		"taskmgr://store/issue/abc-y9gcem%2F..%2Fx", // no percent-decoding
	} {
		if l, err := tasks.ParseLink(s); !errors.Is(err, tasks.ErrInvalidLink) {
			t.Errorf("ParseLink(%q) = %+v, %v; want ErrInvalidLink", s, l, err)
		}
	}
}

func TestParseLink_ReadsAQueryLink(t *testing.T) {
	for s, want := range map[string]tasks.Link{
		"taskmgr://ts/query":          {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query/":         {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query?":         {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query?q=ready":  {Store: "ts", Kind: tasks.LinkQuery, Expr: "ready"},
		"taskmgr://ts/query/?q=ready": {Store: "ts", Kind: tasks.LinkQuery, Expr: "ready"},
		// + and %20 both read as a space, so a hand-written link may use either.
		"taskmgr://ts/query?q=type+%3D%3D+%22bug%22":     {Store: "ts", Kind: tasks.LinkQuery, Expr: `type == "bug"`},
		"taskmgr://ts/query?q=type%20%3D%3D%20%22bug%22": {Store: "ts", Kind: tasks.LinkQuery, Expr: `type == "bug"`},
		"taskmgr://ts/query?limit=5&reverse=true&sort=id&all=true&q=ready": {
			Store: "ts", Kind: tasks.LinkQuery, Expr: "ready", IncludeClosed: true, Sort: tasks.SortID, Reverse: true, Limit: 5},
		"taskmgr://ts/query?sort=work": {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query?limit=0":   {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query?q=":        {Store: "ts", Kind: tasks.LinkQuery},
		"TASKMGR://ts/query?q=ready":   {Store: "ts", Kind: tasks.LinkQuery, Expr: "ready"},
	} {
		got, err := tasks.ParseLink(s)
		if err != nil {
			t.Errorf("ParseLink(%q): %v", s, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLink(%q) = %+v, want %+v", s, got, want)
		}
	}
}

// An unknown parameter is ignored: only q selects, so a parameter a later
// version adds can change the order or the display, never the issues selected.
func TestParseLink_IgnoresAnUnknownQueryParameter(t *testing.T) {
	got, err := tasks.ParseLink("taskmgr://ts/query?q=ready&view=board&view=list&offset=x")
	want := tasks.Link{Store: "ts", Kind: tasks.LinkQuery, Expr: "ready"}
	if err != nil || got != want {
		t.Errorf("ParseLink = %+v, %v; want %+v", got, err, want)
	}
}

func TestParseLink_RefusesWhatIsNotAQueryLink(t *testing.T) {
	for _, s := range []string{
		"taskmgr://ts/query/extra",                   // a segment too many
		"taskmgr://ts/Query",                         // kinds match exactly
		"taskmgr://-ts/query",                        // an invalid store name
		"taskmgr://ts/query?q=ready && priority<=1",  // an unescaped && leaves a parameter with no name
		"taskmgr://ts/query?q=a&&b=1",                // an empty parameter
		"taskmgr://ts/query?q",                       // a parameter with no value
		"taskmgr://ts/query?=x",                      // a value with no name
		"taskmgr://ts/query?q=ready;all=true",        // ; is no separator
		"taskmgr://ts/query?q=ready#top",             // no fragment
		"taskmgr://ts/query?q=%zz",                   // a bad escape
		"taskmgr://ts/query?q=ready&q=blocked",       // a known parameter twice
		"taskmgr://ts/query?q=text+~+%22%1B%5B2J%22", // a C0 control: ESC
		"taskmgr://ts/query?q=text+~+%22%C2%9B2J%22", // a C1 control: CSI
		"taskmgr://ts/query?q=text+~+%22%9B2J%22",    // invalid UTF-8
		"taskmgr://ts/query?view=a&q=%7F",            // DEL
		"taskmgr://ts/query?all=1",
		"taskmgr://ts/query?all=false",
		"taskmgr://ts/query?reverse=yes",
		"taskmgr://ts/query?sort=size",
		"taskmgr://ts/query?limit=-1",
		"taskmgr://ts/query?limit=+3",
		"taskmgr://ts/query?limit=many",
		"taskmgr://ts/query?limit=99999999999999999999",
		"taskmgr://ts/query?q=status+%3D%3D", // no valid expression
	} {
		if l, err := tasks.ParseLink(s); !errors.Is(err, tasks.ErrInvalidLink) {
			t.Errorf("ParseLink(%q) = %+v, %v; want ErrInvalidLink", s, l, err)
		}
	}
}

func TestParseLink_BadExpressionIsAlsoAParseError(t *testing.T) {
	_, err := tasks.ParseLink("taskmgr://ts/query?q=status+%3D%3D")
	var pe *tasks.ParseError
	if !errors.Is(err, tasks.ErrInvalidLink) || !errors.As(err, &pe) {
		t.Fatalf("err = %v; want ErrInvalidLink and a *ParseError", err)
	}
}

func TestLink_StringWritesOneFormOfAQueryLink(t *testing.T) {
	for want, l := range map[string]tasks.Link{
		"taskmgr://ts/query":         {Store: "ts", Kind: tasks.LinkQuery},
		"taskmgr://ts/query?q=ready": {Store: "ts", Kind: tasks.LinkQuery, Expr: "ready"},
		"taskmgr://ts/query?all=true&limit=5&q=type+%3D%3D+%22bug%22+%26%26+text+~+%22a%26b%22&reverse=true&sort=updated": {
			Store: "ts", Kind: tasks.LinkQuery, Expr: `type == "bug" && text ~ "a&b"`, IncludeClosed: true,
			Sort: tasks.SortUpdated, Reverse: true, Limit: 5},
		// A negative limit is no limit, as in Filter.
		"taskmgr://ts/query?q=blocked": {Store: "ts", Kind: tasks.LinkQuery, Expr: "blocked", Limit: -2},
	} {
		if got := l.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", l, got, want)
		}
	}
}

func TestQueryLink_CarriesTheFilterBackThroughItsString(t *testing.T) {
	f := tasks.Filter{Expr: `text ~ "login" && label == "ui"`, IncludeClosed: true, Sort: tasks.SortCreated, Reverse: true, Limit: 7}
	back, err := tasks.ParseLink(tasks.QueryLink("ts", f).String())
	if err != nil {
		t.Fatal(err)
	}
	got, err := back.Filter()
	if err != nil || got != f {
		t.Errorf("Filter() = %+v, %v; want %+v", got, err, f)
	}
	// A link names a result, not a page of it: the offset is not carried.
	if l := tasks.QueryLink("ts", tasks.Filter{Offset: 20}); strings.Contains(l.String(), "20") {
		t.Errorf("the offset leaked into %s", l)
	}
}

func TestLink_FilterRefusesAnIssueLink(t *testing.T) {
	l := tasks.Link{Store: "ts", Kind: tasks.LinkIssue, ID: "abc-y9gcem"}
	if f, err := l.Filter(); !errors.Is(err, tasks.ErrInvalidLink) {
		t.Errorf("Filter() = %+v, %v; want ErrInvalidLink", f, err)
	}
}

func TestParseSortField_ReadsTheCLINames(t *testing.T) {
	for name, want := range map[string]tasks.SortField{
		"": tasks.SortWork, "work": tasks.SortWork, "id": tasks.SortID, "priority": tasks.SortPriority,
		"created": tasks.SortCreated, "updated": tasks.SortUpdated, "closed": tasks.SortClosed,
	} {
		if got, err := tasks.ParseSortField(name); err != nil || got != want {
			t.Errorf("ParseSortField(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := tasks.ParseSortField("Work"); err == nil {
		t.Error(`ParseSortField("Work") succeeded; names match exactly`)
	}
}
