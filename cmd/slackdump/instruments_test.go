// Copyright (c) 2021-2026 Rustam Gilyazov and Contributors.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_initTrace(t *testing.T) {
	t.Run("initialises trace file", func(t *testing.T) {
		testTraceFile := filepath.Join(t.TempDir(), "trace.out")
		stop := initTrace(testTraceFile)
		t.Cleanup(stop)
		assert.FileExists(t, testTraceFile)
	})
}

func Test_checkProgressLog(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.log")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.CreateTemp(dir, "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer stderrFile.Close()
	tests := []struct {
		name    string
		logFile string
		json    bool
		stderr  *os.File
		wantErr bool
	}{
		{"text to stderr", "", false, nil, false},
		{"json to stderr", "", true, nil, true},
		{"json to new file", filepath.Join(dir, "new.log"), true, nil, false},
		{"json to existing file", existing, true, nil, false},
		{"json to file that is stderr", stderrFile.Name(), true, stderrFile, true},
		{"text to existing file", existing, false, nil, false},
		{"text to file that is stderr", stderrFile.Name(), false, stderrFile, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.stderr != nil {
				old := os.Stderr
				os.Stderr = tt.stderr
				defer func() { os.Stderr = old }()
			}
			err := checkProgressLog(tt.logFile, tt.json)
			assert.Equal(t, tt.wantErr, err != nil, "err=%v", err)
		})
	}
}
