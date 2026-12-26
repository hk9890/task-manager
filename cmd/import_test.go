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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The strict decoder is what makes the rename of a key safe: an adapter that
// sends the old name fails, and loses no timestamp.
func TestImport_OldTimestampKey_IsRefusedByName(t *testing.T) {
	root := newStore(t)
	for key, record := range map[string]string{
		"created_at":     `{"title":"x","created_at":"2025-01-01T00:00:00Z"}`,
		"updated_at":     `{"title":"x","updated_at":"2025-01-01T00:00:00Z"}`,
		"closed_at":      `{"title":"x","status":"closed","closed_at":"2025-01-01T00:00:00Z"}`,
		"\"created_at\"": `{"title":"x","comments":[{"body":"c","created_at":"2025-01-01T00:00:00Z"}]}`,
	} {
		envelope := filepath.Join(t.TempDir(), "record.json")
		if err := os.WriteFile(envelope, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, errOut, code := run(t, "--dir", root, "import", "--file", envelope); code != 1 || !strings.Contains(errOut, key) {
			t.Errorf("%s: exit %d, stderr %q; want it refused by name", key, code, errOut)
		}
	}
	if out := mustRun(t, "--dir", root, "list", "--all", "--json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("a refused record left an issue: %s", out)
	}
}
