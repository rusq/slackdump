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

// Package cfg contains common configuration variables.
package cfg

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_legacyHint(t *testing.T) {
	tests := []struct {
		name    string
		cmdName string
		want    string
	}{
		{"archive", "archive", "slackdump convert -f database -o <output_dir> <chunk_dir>"},
		{"dump", "dump", "remove the -legacy flag"},
		{"export", "export", "remove the -legacy flag"},
		{"unknown", "foo", "remove the -legacy flag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, legacyHint(tt.cmdName), tt.want)
		})
	}
}

func TestWarnLegacy(t *testing.T) {
	tests := []struct {
		name          string
		useChunkFiles bool
		cmdName       string
		nilLogger     bool
		wantWarnings  int
		wantContains  []string
	}{
		{
			name:          "archive, legacy enabled",
			useChunkFiles: true,
			cmdName:       "archive",
			wantWarnings:  1,
			wantContains:  []string{LegacyRemovalVersion, "command=archive", "slackdump convert -f database"},
		},
		{
			name:          "dump, legacy enabled",
			useChunkFiles: true,
			cmdName:       "dump",
			wantWarnings:  1,
			wantContains:  []string{LegacyRemovalVersion, "command=dump", "remove the -legacy flag"},
		},
		{
			name:          "nil logger falls back to default",
			useChunkFiles: true,
			cmdName:       "export",
			nilLogger:     true,
			wantWarnings:  1,
			wantContains:  []string{LegacyRemovalVersion, "command=export"},
		},
		{
			name:          "legacy disabled",
			useChunkFiles: false,
			cmdName:       "archive",
			wantWarnings:  0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := UseChunkFiles
			t.Cleanup(func() { UseChunkFiles = old })
			UseChunkFiles = tt.useChunkFiles

			var buf bytes.Buffer
			lg := slog.New(slog.NewTextHandler(&buf, nil))
			if tt.nilLogger {
				oldDefault := slog.Default()
				t.Cleanup(func() { slog.SetDefault(oldDefault) })
				slog.SetDefault(lg)
				lg = nil
			}
			WarnLegacy(context.Background(), lg, tt.cmdName)

			out := buf.String()
			assert.Equal(t, tt.wantWarnings, strings.Count(out, "level=WARN"))
			for _, want := range tt.wantContains {
				assert.Contains(t, out, want)
			}
		})
	}
}
