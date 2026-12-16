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
	"fmt"
	"strings"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// issueRefs reads the issue ids of one command: its id arguments and its edge
// flags. A person pastes an issue link from an agent's reply, so each of them
// also takes the link form taskmgr://<store>/issue/<id> (CLI-SPEC "Links"). The
// link names the store the command runs against, so all the links of one command
// must name one store. Input files and query expressions take the bare id only:
// the SDK never sees the link form.
type issueRefs struct {
	link tasks.Link
}

// bare replaces each issue link in ids with its bare id, in place, and records
// the store it names. A value that starts with the scheme and is no valid link is
// refused, so an old taskmgr://<id> link fails here rather than as a missing issue,
// and so is a link of another kind: read as the empty id, a query link would clear
// a --parent.
func (r *issueRefs) bare(ids []string) error {
	for i, id := range ids {
		if len(id) < len(tasks.LinkScheme) || !strings.EqualFold(id[:len(tasks.LinkScheme)], tasks.LinkScheme) {
			continue
		}
		l, err := tasks.ParseLink(id)
		if err != nil {
			return err
		}
		if l.Kind != tasks.LinkIssue {
			return fmt.Errorf("%q is not an issue link: this argument takes an issue", id)
		}
		if r.link.Store != "" && !strings.EqualFold(r.link.Store, l.Store) {
			return fmt.Errorf("the links name two stores, %q and %q: one command runs against one store", r.link.Store, l.Store)
		}
		r.link = l
		ids[i] = l.ID
	}
	return nil
}

// bareFlag is bare for a flag that holds one id.
func (r *issueRefs) bareFlag(id *string) error {
	ids := []string{*id}
	err := r.bare(ids)
	*id = ids[0]
	return err
}

// open opens the store the links name, or, when no id was a link, the store the
// flags and the directory resolve. --store-name may name the link's store too.
func (r *issueRefs) open() (*tasks.Store, error) {
	if r.link.Store == "" {
		return openStore()
	}
	if flagStoreName != "" && !strings.EqualFold(flagStoreName, r.link.Store) {
		return nil, fmt.Errorf("--store-name %q and the link's store %q differ: a link chooses its store", flagStoreName, r.link.Store)
	}
	s, _, err := tasks.ResolveLink(r.link, logOption())
	return s, err
}
