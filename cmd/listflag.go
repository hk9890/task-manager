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

// listflag.go — the flag type of every option that takes a list.
package cmd

import (
	"encoding/csv"
	"errors"
	"strings"

	"github.com/spf13/pflag"
)

// listValue is pflag's StringSlice with every line of the value read. pflag
// parses a value as CSV and keeps the first record only, so a flag given the
// output of a command, one id per line, would drop every id but the first.
type listValue struct{ items *[]string }

// listVar defines a list flag: repeatable, and each value may hold several
// items, separated by commas or line breaks.
func listVar(f *pflag.FlagSet, items *[]string, name, usage string) {
	f.Var(listValue{items}, name, usage)
}

func (v listValue) Set(raw string) error {
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return err
	}
	if len(records) == 0 && raw != "" {
		return errors.New("the value holds no item")
	}
	// An empty value is an empty list, not a flag that was not given:
	// --set-labels '' clears the labels.
	if *v.items == nil {
		*v.items = []string{}
	}
	for _, record := range records {
		*v.items = append(*v.items, record...)
	}
	return nil
}

func (v listValue) Type() string   { return "stringSlice" }
func (v listValue) String() string { return strings.Join(v.GetSlice(), ",") }

// Append, Replace and GetSlice are pflag.SliceValue, by which resetFlags empties
// the flag between two invocations.
func (v listValue) Append(item string) error     { *v.items = append(*v.items, item); return nil }
func (v listValue) Replace(items []string) error { *v.items = items; return nil }
func (v listValue) GetSlice() []string {
	if v.items == nil {
		return nil
	}
	return *v.items
}
