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
	"strings"
)

// LinkScheme opens every taskmgr link: taskmgr://<store>/<kind>/<rest>
// (CLI-SPEC "Links").
const LinkScheme = "taskmgr://"

// LinkKind names what a link points at: the segment after the store.
type LinkKind string

// LinkIssue is the kind of an issue link, taskmgr://<store>/issue/<id>.
const LinkIssue LinkKind = "issue"

// ErrInvalidLink reports a value that starts with LinkScheme but is not a link
// this version reads: a wrong shape, an invalid store name or issue ID, or a kind
// it does not know.
var ErrInvalidLink = errors.New("invalid taskmgr link")

// Link is a parsed taskmgr link. Store is the registry name of a central store;
// ID is the issue ID of a LinkIssue link.
type Link struct {
	Store string
	Kind  LinkKind
	ID    string
}

// String returns the link in its one written form.
func (l Link) String() string {
	return LinkScheme + l.Store + "/" + string(l.Kind) + "/" + l.ID
}

// ParseLink reads s as a taskmgr link. The scheme matches in any case and one
// trailing slash is dropped, because a launcher may hand a click handler the
// link in either shape. A kind this version does not know is refused rather than
// read as an issue, so a link kind added later fails loudly in an older reader.
// Every failure wraps ErrInvalidLink.
func ParseLink(s string) (Link, error) {
	n := len(LinkScheme)
	if len(s) < n || !strings.EqualFold(s[:n], LinkScheme) {
		return Link{}, fmt.Errorf("%w: %q does not start with %s", ErrInvalidLink, s, LinkScheme)
	}
	path, _, hasQuery := strings.Cut(strings.TrimSuffix(s[n:], "/"), "?")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return Link{}, fmt.Errorf("%w: %q: want %s<store>/issue/<id>", ErrInvalidLink, s, LinkScheme)
	}
	l := Link{Store: parts[0], Kind: LinkKind(parts[1])}
	if l.Kind != LinkIssue {
		return Link{}, fmt.Errorf("%w: %q: unknown link kind %q", ErrInvalidLink, s, l.Kind)
	}
	if len(parts) != 3 || hasQuery {
		return Link{}, fmt.Errorf("%w: %q: want %s<store>/issue/<id>", ErrInvalidLink, s, LinkScheme)
	}
	l.ID = parts[2]
	if !validStoreName(l.Store) {
		return Link{}, fmt.Errorf("%w: %q: %q is not a valid store name", ErrInvalidLink, s, l.Store)
	}
	if !validIssueID(l.ID) {
		return Link{}, fmt.Errorf("%w: %q: %q is not a valid issue ID", ErrInvalidLink, s, l.ID)
	}
	return l, nil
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
