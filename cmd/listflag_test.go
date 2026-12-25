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
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// `--blocked-by "$(taskmgr list --json | jq -r '.[].id')"` gives one id per line.
func TestListFlags_OneItemPerLine_KeepEveryItem(t *testing.T) {
	isolatedHome(t)
	root := newStore(t)
	create := func(args ...string) string {
		t.Helper()
		out, errOut, code := run(t, append([]string{"--dir", root, "--json", "create", "--title", "x"}, args...)...)
		if code != 0 {
			t.Fatalf("create %q: exit %d, %s", args, code, errOut)
		}
		var got createResultDTO
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		return got.ID
	}
	show := func(id string) issueDTO {
		t.Helper()
		out, _, _ := run(t, "--dir", root, "--json", "show", id)
		var got []issueDTO
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
			t.Fatalf("show %s: %v\n%s", id, err, out)
		}
		return got[0]
	}
	ids := []string{create(), create(), create()}
	slices.Sort(ids)

	lines := strings.Join(ids, "\n")
	id := create("--blocked-by", lines, "--related", ids[0]+","+ids[1]+"\r\n"+ids[2]+"\n", "--label", "a\nb,c", "--label", "d")
	got := show(id)
	for name, list := range map[string][]string{"blocked_by": got.BlockedBy, "related": got.Related} {
		if slices.Sort(list); !slices.Equal(list, ids) {
			t.Errorf("%s = %q, want %q", name, list, ids)
		}
	}
	if slices.Sort(got.Labels); !slices.Equal(got.Labels, []string{"a", "b", "c", "d"}) {
		t.Errorf("labels = %q, want a b c d", got.Labels)
	}

	if _, errOut, code := run(t, "--dir", root, "update", id, "--remove-label", "a\nb", "--add-label", "e\nf"); code != 0 {
		t.Fatalf("update: %s", errOut)
	}
	if got := show(id); strings.Join(slices.Sorted(slices.Values(got.Labels)), " ") != "c d e f" {
		t.Errorf("labels after the update = %q, want c d e f", got.Labels)
	}
	if _, errOut, code := run(t, "--dir", root, "update", id, "--set-labels", "x\ny"); code != 0 {
		t.Fatalf("update --set-labels: %s", errOut)
	}
	if got := show(id); strings.Join(slices.Sorted(slices.Values(got.Labels)), " ") != "x y" {
		t.Errorf("labels after --set-labels = %q, want x y", got.Labels)
	}
	if _, errOut, code := run(t, "--dir", root, "update", id, "--set-labels", ""); code != 0 {
		t.Fatalf("update --set-labels '': %s", errOut)
	}
	if got := show(id); len(got.Labels) != 0 {
		t.Errorf("labels after --set-labels '' = %q, want none", got.Labels)
	}
	if _, _, code := run(t, "--dir", root, "create", "--title", "x", "--label", "\n"); code != 1 {
		t.Errorf("--label with a line break only: exit %d, want 1", code)
	}
	both := create("--label", "a,b")
	if out, _, _ := run(t, "--dir", root, "list", "--label", "a\nb\n"); !strings.Contains(out, both) {
		t.Errorf("list --label with one label per line = %q, want %s", out, both)
	}
	// Nothing of one invocation stays for the next.
	if got := show(create()); len(got.Labels)+len(got.BlockedBy) != 0 {
		t.Errorf("a create without list flags holds %q and %q", got.Labels, got.BlockedBy)
	}
}

func TestStoreName_Empty_RefusedNotReadAsNoFlag(t *testing.T) {
	isolatedHome(t)
	root := newStore(t)
	for _, value := range []string{"", " "} {
		_, errOut, code := run(t, "--dir", root, "--store-name", value, "create", "--title", "meant for another store")
		if code != 1 || !strings.Contains(errOut, "--store-name needs a store name") {
			t.Errorf("--store-name %q: exit %d, stderr %q; want 1 naming the flag", value, code, errOut)
		}
	}
	if out, _, _ := run(t, "--dir", root, "--json", "list"); strings.TrimSpace(out) != "[]" {
		t.Errorf("an issue was filed in the store of the directory: %s", out)
	}
}
