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

package cfg

import (
	"context"
	"log/slog"
)

// LegacyRemovalVersion is the version in which the -legacy (chunk file
// storage) flag will be removed.
const LegacyRemovalVersion = "v4.7.0"

// legacyHint returns the migration advice for the given command when the
// -legacy flag is used.
func legacyHint(cmdName string) string {
	switch cmdName {
	case "archive":
		return "remove the -legacy flag; convert existing chunk archives with: slackdump convert -f database -o <output_dir> <chunk_dir>"
	default:
		return "remove the -legacy flag; the output format is unaffected"
	}
}

// WarnLegacy logs a deprecation warning if the -legacy flag is set.  It is a
// no-op otherwise.
func WarnLegacy(ctx context.Context, lg *slog.Logger, cmdName string) {
	if !UseChunkFiles {
		return
	}
	if lg == nil {
		lg = slog.Default()
	}
	lg.WarnContext(ctx, "-legacy (chunk file storage) is deprecated and will be removed in "+LegacyRemovalVersion,
		"command", cmdName,
		"migrate", legacyHint(cmdName),
	)
}
