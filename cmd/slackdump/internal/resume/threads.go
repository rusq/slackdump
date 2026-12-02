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

package resume

import (
	"github.com/jmoiron/sqlx"

	"github.com/rusq/slackdump/v4/internal/chunk/backend/dbase"
	"github.com/rusq/slackdump/v4/stream"
)

func registerThreadFlags() {
	CmdResume.Flag.BoolVar(&resumeFlags.IncludeThreads, "threads", false, "include threads (slow, and flaky business)")
	CmdResume.Flag.BoolVar(&resumeFlags.SkipCompleteThreads, "skip-complete-threads", false, "skip threads where DB already has all replies (faster, but won't detect edits/deletes)")
	resumeFlags.SkipStaleThreads = new(extDuration)
	CmdResume.Flag.Var(resumeFlags.SkipStaleThreads, "skip-stale-threads", "skip thread entities whose latest reply is older than this `duration` (default: disabled)")
}

// threadResumeOptions groups options for ordinary message threads and canvas
// discussions because --skip-complete-threads controls completeness checks for both.
func threadResumeOptions(conn *sqlx.DB, skipComplete bool) []stream.Option {
	opts := []stream.Option{stream.OptIncludeOlderCanvasRoots()}
	if skipComplete {
		opts = append(opts,
			stream.OptSkipThreadFunc(dbase.NewThreadSkipper(conn)),
			stream.OptSkipCanvasThreadFunc(dbase.NewCanvasThreadSkipper(conn)),
		)
	}
	return opts
}
