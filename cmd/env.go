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

// env.go — the one place cmd/ reads the process environment (CODING.md § Where
// changes go). The SDK reads its own variables through sdk/tasks/internal/env,
// which cmd/ cannot import; TestEnvReads_GoThroughTheSeam keeps every other cmd/
// file off os.Getenv, os.LookupEnv, os.Environ, os.UserHomeDir and os.Hostname.

package cmd

import "os"

// getenv returns the value of one environment variable, "" when it is unset.
func getenv(key string) string { return os.Getenv(key) }

// environ returns the whole environment, for a child process that inherits it.
func environ() []string { return os.Environ() }
