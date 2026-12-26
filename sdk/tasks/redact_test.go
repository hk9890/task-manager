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
	"encoding/json"
	"os"
	"testing"
)

// cmd/ has a redactor of its own, withoutLogin, which a test there runs over the
// same cases.
func TestRedactUserinfo_SharedCases_KeepNoCredential(t *testing.T) {
	data, err := os.ReadFile("testdata/url_credentials.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ In, Want string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("the file holds no case: the test checked nothing")
	}
	for _, tc := range cases {
		if got := redactUserinfo(tc.In); got != tc.Want {
			t.Errorf("redactUserinfo(%q) = %q, want %q", tc.In, got, tc.Want)
		}
	}
}
