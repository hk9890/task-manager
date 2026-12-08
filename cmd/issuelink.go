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

import "strings"

// issueLinkScheme opens the issue link form taskmgr://<id> (CLI-SPEC "Issue
// links"). A person pastes a link from an agent's reply, so an issue-id argument
// and an edge flag accept it. Input files and query expressions do not: they
// carry the bare id, and the SDK never sees the link form.
const issueLinkScheme = "taskmgr://"

// bareID returns the bare id of an issue link, and any other value unchanged.
func bareID(id string) string {
	return strings.TrimPrefix(id, issueLinkScheme)
}

// bareIDs replaces each issue link in ids with its bare id, in place, so that
// the SDK call and the command's output both see only the id.
func bareIDs(ids []string) {
	for i, id := range ids {
		ids[i] = bareID(id)
	}
}
