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

// FuzzParseLink: ParseLink never panics, and a link it reads writes one form
// that reads back to the same link and writes the same form again.
//
//	go test -run=FuzzParseLink ./tasks/                        -- seed corpus only (CI)
//	go test -fuzz=FuzzParseLink -fuzztime=30s ./tasks/         -- actual fuzzing

import (
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

func FuzzParseLink(f *testing.F) {
	for _, s := range []string{
		"taskmgr://ts/issue/abc-y9gcem",
		"taskmgr://ts/query",
		"taskmgr://ts/query/?q=ready",
		"taskmgr://ts/query?q=type+%3D%3D+%22bug%22&all=true&sort=id&reverse=true&limit=3",
		"taskmgr://ts/query?q=text%20~%20%22a%26b%22&view=x&view=y",
		"taskmgr://ts/query?sort=work&limit=0&q=",
		"taskmgr://ts/query?q=ready && x",
		"TASKMGR://Ts/query?q=%E2%9C%93",
		"taskmgr://ts/query?q=label+in+%5B%22a%22%2C%22b%22%5D",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l, err := tasks.ParseLink(s)
		if err != nil {
			return
		}
		written := l.String()
		back, err := tasks.ParseLink(written)
		if err != nil {
			t.Fatalf("ParseLink(%q) = %+v, whose String %q does not read back: %v", s, l, written, err)
		}
		if back != l {
			t.Fatalf("ParseLink(%q) = %+v, but its String %q reads back as %+v", s, l, written, back)
		}
		if again := back.String(); again != written {
			t.Fatalf("String is not one form: %q, then %q", written, again)
		}
	})
}
