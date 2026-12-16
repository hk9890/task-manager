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

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hk9890/task-manager/sdk/tasks/internal/query"
)

// LinkScheme opens every taskmgr link: taskmgr://<store>/<kind>/<rest>
// (CLI-SPEC "Links").
const LinkScheme = "taskmgr://"

// LinkKind names what a link points at: the segment after the store.
type LinkKind string

const (
	// LinkIssue is the kind of an issue link, taskmgr://<store>/issue/<id>.
	LinkIssue LinkKind = "issue"
	// LinkQuery is the kind of a query link,
	// taskmgr://<store>/query?q=<expr>&all=true&sort=<field>&reverse=true&limit=<n>.
	LinkQuery LinkKind = "query"
)

// ErrInvalidLink reports a value that starts with LinkScheme but is not a link
// this version reads: a wrong shape, an invalid store name, issue ID, query
// parameter or filter expression, or a kind it does not know.
var ErrInvalidLink = errors.New("invalid taskmgr link")

// Link is a parsed taskmgr link. Store is the registry name of a central store.
// ID is the issue ID of a LinkIssue link. The other fields are the query of a
// LinkQuery link, as the Filter fields of the same names: Expr is the only one
// that selects issues, and Limit is 0 for no limit.
type Link struct {
	Store         string
	Kind          LinkKind
	ID            string
	Expr          string
	IncludeClosed bool
	Sort          SortField
	Reverse       bool
	Limit         int
}

// QueryLink is the query link of store that selects and orders what f does.
// A link has no offset: it names a result, not a page of it. ParseLink refuses
// the String of a link whose Expr holds a control character other than a tab
// or a line break.
func QueryLink(store string, f Filter) Link {
	return Link{Store: store, Kind: LinkQuery, Expr: f.Expr, IncludeClosed: f.IncludeClosed,
		Sort: f.Sort, Reverse: f.Reverse, Limit: f.Limit}
}

// Filter is the Filter a query link runs. An issue link has none.
func (l Link) Filter() (Filter, error) {
	if l.Kind != LinkQuery {
		return Filter{}, fmt.Errorf("%w: %s is a %s link, not a query link", ErrInvalidLink, l, l.Kind)
	}
	return Filter{Expr: l.Expr, IncludeClosed: l.IncludeClosed, Sort: l.Sort, Reverse: l.Reverse, Limit: l.Limit}, nil
}

// String returns the link in its one written form. A query link writes its
// parameters in key order and leaves out each one that has its default value.
func (l Link) String() string {
	if l.Kind != LinkQuery {
		return LinkScheme + l.Store + "/" + string(l.Kind) + "/" + l.ID
	}
	v := url.Values{}
	if l.Expr != "" {
		v.Set("q", l.Expr)
	}
	if l.IncludeClosed {
		v.Set("all", "true")
	}
	if l.Sort != SortWork {
		v.Set("sort", string(l.Sort))
	}
	if l.Reverse {
		v.Set("reverse", "true")
	}
	if l.Limit > 0 {
		v.Set("limit", strconv.Itoa(l.Limit))
	}
	s := LinkScheme + l.Store + "/" + string(LinkQuery)
	if len(v) > 0 {
		s += "?" + v.Encode()
	}
	return s
}

// ParseLink reads s as a taskmgr link. The scheme matches in any case and one
// trailing slash is dropped, because a launcher may hand a click handler the
// link in either shape. A kind this version does not know is refused rather than
// read as an issue, so a link kind added later fails loudly in an older reader.
// A query parameter this version does not know is ignored: only q selects
// issues, so a parameter added later changes the order or the display of the
// result and never widens it. Every failure wraps ErrInvalidLink; a q that is no
// valid filter expression also wraps its *ParseError.
func ParseLink(s string) (Link, error) {
	n := len(LinkScheme)
	if len(s) < n || !strings.EqualFold(s[:n], LinkScheme) {
		return Link{}, fmt.Errorf("%w: %q does not start with %s", ErrInvalidLink, s, LinkScheme)
	}
	path, rawQuery, hasQuery := strings.Cut(s[n:], "?")
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	if len(parts) < 2 {
		return Link{}, fmt.Errorf("%w: %q: want %s<store>/<kind>", ErrInvalidLink, s, LinkScheme)
	}
	l := Link{Store: parts[0], Kind: LinkKind(parts[1])}
	switch l.Kind {
	case LinkIssue:
		if len(parts) != 3 || hasQuery {
			return Link{}, fmt.Errorf("%w: %q: want %s<store>/issue/<id>", ErrInvalidLink, s, LinkScheme)
		}
		l.ID = parts[2]
		if !validIssueID(l.ID) {
			return Link{}, fmt.Errorf("%w: %q: %q is not a valid issue ID", ErrInvalidLink, s, l.ID)
		}
	case LinkQuery:
		if len(parts) != 2 {
			return Link{}, fmt.Errorf("%w: %q: want %s<store>/query?<parameters>", ErrInvalidLink, s, LinkScheme)
		}
		if err := l.readQuery(rawQuery); err != nil {
			return Link{}, fmt.Errorf("%w: %q: %w", ErrInvalidLink, s, err)
		}
	default:
		return Link{}, fmt.Errorf("%w: %q: unknown link kind %q", ErrInvalidLink, s, l.Kind)
	}
	if !validStoreName(l.Store) {
		return Link{}, fmt.Errorf("%w: %q: %q is not a valid store name", ErrInvalidLink, s, l.Store)
	}
	return l, nil
}

// readQuery reads the parameters of a query link into l. A parameter without
// "=" or with an empty key is refused, so an unescaped "&&" in a hand-written q
// fails instead of cutting the expression short. A known parameter may appear
// once, and a value with a control character or invalid UTF-8 is refused, because
// a viewer prints the expression back.
func (l *Link) readQuery(raw string) error {
	if strings.Contains(raw, "#") {
		return errors.New(`a query link has no fragment: write "#" in q as %23`)
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return err
	}
	for _, pair := range strings.Split(raw, "&") {
		if raw != "" && (pair == "" || !strings.Contains(pair, "=") || strings.HasPrefix(pair, "=")) {
			return fmt.Errorf("parameter %q has no name or no value: escape & in q as %%26", pair)
		}
	}
	for key, values := range v {
		switch key {
		case "q", "all", "sort", "reverse", "limit":
		default:
			continue
		}
		if len(values) > 1 {
			return fmt.Errorf("parameter %s is given %d times", key, len(values))
		}
		if !utf8.ValidString(values[0]) || strings.ContainsFunc(values[0], printsAsControl) {
			return fmt.Errorf("parameter %s holds a control character or invalid UTF-8", key)
		}
	}
	l.Expr = v.Get("q")
	if _, err := query.Compile(l.Expr); err != nil {
		return err
	}
	if l.IncludeClosed, err = trueFlag(v, "all"); err != nil {
		return err
	}
	if l.Reverse, err = trueFlag(v, "reverse"); err != nil {
		return err
	}
	if l.Sort, err = ParseSortField(v.Get("sort")); err != nil {
		return err
	}
	if v.Has("limit") {
		n, err := strconv.Atoi(v.Get("limit"))
		if err != nil || n < 0 || strings.ContainsAny(v.Get("limit"), "+-") {
			return fmt.Errorf("limit %q is not a count", v.Get("limit"))
		}
		l.Limit = n
	}
	return nil
}

// printsAsControl reports a control character other than the tab and the line
// breaks the query language reads as white space (QUERY-SPEC): a C0 or C1 control,
// such as ESC or CSI, would drive the terminal of a viewer that prints q back.
func printsAsControl(r rune) bool {
	return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
}

// trueFlag reads a parameter that is either absent or "true".
func trueFlag(v url.Values, key string) (bool, error) {
	if !v.Has(key) {
		return false, nil
	}
	if v.Get(key) != "true" {
		return false, fmt.Errorf("%s=%q: the only value is true", key, v.Get(key))
	}
	return true, nil
}

// matchLinkStore picks the registered store a link's store name names: the exact
// name, else the one name that differs from it only in case. A launcher may
// lower-case the part after the scheme, as it would a URL host.
func matchLinkStore(name string, registered []string) (string, error) {
	var folded []string
	for _, r := range registered {
		if r == name {
			return r, nil
		}
		if strings.EqualFold(r, name) {
			folded = append(folded, r)
		}
	}
	switch len(folded) {
	case 0:
		return "", fmt.Errorf("%w: %q", ErrStoreNotRegistered, name)
	case 1:
		return folded[0], nil
	}
	return "", fmt.Errorf("link names store %q, and the stores %s differ from it only in case: select one with its exact name",
		name, strings.Join(folded, ", "))
}
