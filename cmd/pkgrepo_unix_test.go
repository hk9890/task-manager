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

//go:build unix

package cmd

import (
	"bytes"
	"context"
	"os/exec"
	"testing"
	"time"
)

// cmd.WaitDelay is not set, so the run returns only when no process holds the
// output open.
func TestRunInOwnGroup_OutOfTime_EndsTheChildThatHoldsTheOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 30 & wait")
	var out bytes.Buffer
	cmd.Stdout = &out

	start := time.Now()
	if err := runInOwnGroup(cmd); err == nil {
		t.Error("a killed run reports no error")
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("the run took %v: it waited for the child", took)
	}
}
