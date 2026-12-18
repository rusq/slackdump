# What's New?

## v4.6.1

### New Features

- **Progress display** for `slackdump archive` and `slackdump resume`: the
  opt-in `-progress` flag shows channel and thread progress on stderr,
  redrawn every `-progress-interval` (default `5s`). Log messages, including
  rate-limit notices, still print above the panel. When stderr is not a
  terminal, a summary is printed at the end of the run. Contributed by
  [@volker-fr](https://github.com/volker-fr) (#772).

### Deprecations

- The `-legacy` flag (chunk file storage) is deprecated and will be removed in
  v4.7.0. `archive`, `dump` and `export` now log a warning when it is set. For
  `archive`, convert existing chunk archives with
  `slackdump convert -f database -o <output_dir> <chunk_dir>`; for `dump` and
  `export`, remove the flag, as the output format is unaffected.

### Bug Fixes

- Archiving no longer logs a "canvas discussions unavailable … missing thread
  metadata" warning for every Canvas that has never had a comment. Slack sends
  no thread table for such Canvases, and Slackdump now reads that as "no
  discussions".
- Channel members are now fetched 1000 per request instead of Slack's
  default 100, so large channels need about 10 times fewer
  `conversations.members` calls (#784). Enterprise workspaces fetch members
  differently and are not affected.
- An expired or revoked session (`invalid_auth`, `not_authed`,
  `token_revoked`, `token_expired`, `account_inactive`) during Canvas
  processing now stops the run with an error. Previously, most of these were
  logged as a warning, and the run finished successfully with the Canvas
  discussions missing.
- Canvas warnings now give a readable reason (not visible to this user, no
  access, Canvas deleted) whichever Slack API call failed.
- `conversations.members`, `files.info` and the Canvas comment lookup no
  longer share the rate limit of `conversations.history`, so fetching member
  lists for large channels does not hold up message downloads. File search
  now has its own rate limit instead of sharing message search's.
- Slack links with a too-short message ID, such as `/archives/C1/p123`, no
  longer crash Slackdump when given on the command line or opened in the
  viewer (`slackdump view`). The viewer redirects such links, and links with
  an invalid `thread_ts`, to the channel page.
- MCP server (`slackdump mcp`):
  - Calling `command_help` twice for the same command, or once for `mcp`,
    crashed the server. It now works, and a failure in any tool is returned
    as an error instead of stopping the server.
  - `get_messages` and `get_thread` return `[]` instead of `null` when nothing
    matches.
  - Tools now carry correct annotations: read tools are marked read-only and
    non-destructive. `load_source` stays marked destructive, because opening
    an older archive upgrades its database in place.
  - `get_messages` now includes thread replies that were also sent to the
    channel.
  - The server warns when `-listen` binds to an address other than loopback,
    as the HTTP transport has no authentication.
  - Shutdown of the HTTP transport no longer hangs on a client that does not
    disconnect; it gives up after 5 seconds.
  - The server reports the Slackdump version to clients instead of `1.0.0`.
  - `slackdump mcp` no longer prints the version banner on stdout, where it
    came before the JSON-RPC stream of the stdio transport.

### Documentation

- `slackdump help resume` now explains how resume chooses each channel's
  start time, why dormant channels are re-fetched on every run, and how
  `-time-from` and `-skip-stale-channels` interact with it (#779).
- Updated the `slackdump.1` man page to the current commands and flags.

## v4.6.0

### New Features

- **Canvas discussions** (#642): archives now include Canvas comment threads,
  which Slack keeps in hidden conversations outside ordinary channel history.
  Slackdump finds the comment roots, fetches their replies and attachments, and
  stores them in chunk and database archives. The viewer and static HTML
  output show these discussions next to the Canvas. Fetching them needs a
  client-token (`xoxc`) session; other sessions archive as before, without
  Canvas discussions. Resume keeps older Canvas comment roots so replies added
  to them later are still picked up.

- **Keep your presence active**: `slackdump tools lookalive` keeps your Slack
  presence green while it runs, by sending the same activity signals as the
  Slack client over its websocket connection.

- **Resumable database deduplication**: `slackdump tools dedupe -execute`
  processes large archives in batches and commits a checkpoint with each
  batch. If a run stops, rerun `slackdump tools dedupe -execute` with the same
  `-mode` to continue from the last committed batch; this also continues
  cleanup started by `slackdump resume -dedupe`. Archive writes or a change of
  mode start a fresh pass. `-execute` now removes duplicates directly without
  printing a preview first.

- **HTTPS proxy support**: Slackdump now honours the `HTTPS_PROXY` and
  `NO_PROXY` environment variables (and their lowercase forms) for Slack API
  requests, so it can run where traffic must go through a forward proxy.

### Security

- `slackdump tools redownload` now downloads only HTTPS URLs on Slack file
  hosts (`files.slack.com` and `files.slack-gov.com`) and follows redirects
  only to Slack hosts. Download requests carry your Slack credentials, so a
  crafted archive could otherwise make Slackdump send them to another host
  (#756). Other URLs are skipped and counted in a warning. This fix is based
  on a security report from Jackey Dalva
  ([@djack90](https://github.com/djack90)). We thank Jackey for the report.

- The viewer (`slackdump view`) rejected empty channel IDs in URLs but
  accepted encoded path separators. A request like
  `/archives/C123-..%2F..%2F..%2Fother%2FC123` could read chunk files from
  outside the archive directory. The viewer now refuses these IDs, and chunk
  archives check every file ID they open, so the MCP server and other callers
  that pass a channel ID are protected too. Reported by
  [@benchmeister](https://github.com/benchmeister).

### Behavior Changes

- If exclusions remove every explicitly included conversation (for example,
  `slackdump archive C123 ^C123`), Slackdump now stops with a "nothing to do"
  error instead of falling back to discovering and archiving all channels.
  `slackdump resume -refresh` still discovers channels and processes all of
  them except the excluded ones.
- Exclusions now take precedence over includes of the same conversation even
  when the include has a different date range.
- Dedupe now keeps the copy from a finished session with the highest chunk ID,
  so cleaning up unfinished sessions cannot remove the only remaining copy.

### Upgrade Notes

- Archive databases are upgraded on first open with this version. The
  upgrade adds Canvas message chunk types, a message index used by dedupe, and
  a dedupe checkpoint table. Building the index on a large archive can take
  extra time and disk space. The checkpoint table is created without SQLite
  `STRICT` mode, so tools built with SQLite older than 3.37 can still read the
  archive.

### Bug Fixes

- Read-only Slack API calls for channel history, thread replies, and Canvas
  file info now retry the transient Slack errors `invalid_auth`,
  `fatal_error`, `internal_error`, and `service_unavailable` using the
  configured retry count and backoff (#769).
- Retrying a failed thread replies page no longer loses the pagination cursor.
- When all retry attempts fail, the error now names the last failure instead
  of printing `%!s(<nil>)`.
- Enterprise Grid: requests no longer fail with `not_authed` right after a
  rate-limit retry, which aborted search and listing (#746).
- Thread replies with a message subtype, such as bot messages and file shares,
  were left out when reading database archives, so `dump`, `convert`, and the
  viewer omitted them (#754). They are now included.
- `slackdump tools cleanup` now also deletes the messages, channels, files,
  and other rows belonging to removed sessions, instead of leaving them
  orphaned in the database (#755).
- `slackdump list channels -no-chan-cache` now disables the channel cache;
  previously the flag enabled it (#745).
- `slackdump resume -refresh -member-only` now skips newly discovered public
  channels that the current user has not joined (#758). Channels already in
  the resume list are still processed.
- `slackdump resume -skip-complete-threads` checks complete threads with a
  bounded query, and still downloads files attached to thread parents whose
  replies are skipped.
- Fixed MCP archive switching so `load_source` waits for active reads before
  closing the previous archive (#753). Failed opens or canceled waits leave
  the previous archive active, queued reads can be canceled, and the server
  closes the active archive at shutdown.
- Fix slow database deduplication on large channels (#750), including cleanup
  after `resume -dedupe`. `slackdump tools dedupe` preview opens the archive
  read-only and does not build the new index; on an archive without it,
  preview prints a note suggesting to open the archive once with a command
  such as `slackdump view` first.
- Canvas comment warnings now state the reason, such as missing viewing
  permission, access denied, a deleted Canvas, or missing thread metadata.
  The full error is logged at debug level.
- Restored Playwright driver installation for the Playwright login path, and
  recover automatically from an incomplete driver download.
- The viewer (`slackdump view`) returned 404 for attachments whose names
  contain `..` or start with `~`, such as `release..notes.txt` or
  `~draft.docx`. They now download normally.

## v4.5.0

### New Features

- **More flexible database deduplication**: `slackdump tools dedupe` now
  supports `-mode message-key`, which collapses messages by channel and
  timestamp. This is useful after merging exports where Slack regenerated
  volatile JSON fields. It remains opt-in: it keeps the latest row and can
  discard older edited or reaction variants with the same timestamp.

- **Codex MCP project scaffolding**: `slackdump mcp -new codex <directory>`
  creates a project-scoped `.codex/config.toml` and bundled Slackdump skills.
  The Copilot scaffold and documentation now use VS Code's `.mcp.json` and
  `mcpServers` configuration format.

- **Viewer landing preference**: the live viewer now offers a Settings control
  to open conversations at the oldest message (the default) or the latest
  message, plus a one-time **Jump to latest** action. The preference is stored
  in browser local storage and never changes the archive or static HTML output.

### Security and Upgrade Notes

The security fixes in this release were informed by a security report compiled
by Cornelius Roemer. We thank Cornelius for the analysis that served as the
basis for this work.

- **Viewer host protection**: `slackdump view` now accepts only localhost,
  loopback hosts, and the host named by `-listen` by default. If you expose the
  viewer through a LAN address or reverse proxy, repeat
  `-allow-host <hostname-or-ip>` for each expected Host header.

- **Safer viewer and static HTML output**: viewer responses use security
  headers, archived Canvas markup is sanitized and sandboxed, and static
  Canvas attachments are written as sanitized documents.

- **Fail-closed self-update verification**: `slackdump tools update` now
  requires one valid, unambiguous SHA-256 entry in `checksums.txt` before it
  extracts a downloaded release asset. Release publishers must include that
  file and an entry for every installable asset.

- **Export credential warning**: when `-export-token` is used, Slackdump now
  warns that the token is embedded in file URLs; sharing that export also shares
  the credential's access. Download error messages also redact URL credentials.

- **Go 1.26 is now required** to build Slackdump from source.

### Bug Fixes

- Fixed a conversation pipeline shutdown deadlock and ensured cancellation
  stops queued channel and thread work cleanly.
- Fixed channel timelines so they retain empty thread parents and show the
  refreshed parent after a direct thread resume.
- `slackdump tools dedupe` now uses index-friendly predicates for non-null
  keys, preventing very slow preview runs on archives with many duplicate
  channel-user rows.
- Archiving with `-channel-users` now treats Slack's `user_not_found` response
  as non-fatal and stores de-duplicated channel membership lists.
- Export, conversion, and merge workflows now skip Slack `tombstone`,
  `hidden_by_limit`, and `external` file records instead of failing.
- Updated the Slack Edge bootstrap endpoint to `client.init`, improving
  compatibility with current Slack responses.

## v4.4.0

### New Features

- **Faster, more selective resume**: `slackdump resume` now supports
  `-skip-complete-threads`, `-skip-stale-threads <duration>`, and
  `-skip-stale-channels <duration>` to avoid re-fetching thread or channel
  entities that are already complete or have gone dormant.  Stale filters run
  before any Slack API calls and exit successfully as a no-op when everything is
  filtered out.

- **Post-resume dedupe**: `slackdump resume -dedupe` runs duplicate cleanup
  automatically after a successful resume, using the same cleanup logic as
  `slackdump tools dedupe`.

- **Improved interactive login compatibility**: browser-based workspace login
  now prefers an installed system browser for the interactive "Login in
  Browser" flow, working around Slack rejecting the bundled Chromium revision.
  Use `slackdump workspace new -bundled-browser` to force the previous bundled
  browser behaviour.

- **Viewer static and interactive polish**: the archive viewer now has shared
  viewer-side JavaScript for side-panel state, active-channel highlighting,
  connection-status handling, and tab keyboard navigation.  Static HTML output
  also supports user profile panels via anchors, and viewer layout has improved
  responsive behaviour.

- **Wizard help pager**: command wizards now expose a Help menu item backed by
  a scrollable pager, with centralised key bindings and consistent help styling
  across TUI components.

- **Replit + Google Drive backup recipe**: `contrib/replit_drive_backup`
  contains a resumable uploader that mirrors a Slackdump archive directory to
  Google Drive from a Replit workspace.

### Bug Fixes

- `thread_not_found` is now treated as a non-critical thread fetch result, so
  stale or deleted threads no longer fail a run.
- `slackdump resume -threads -skip-complete-threads` now keeps direct thread
  resume items and applies the complete-thread check after the first successful
  `conversations.replies` page.
- Resume now distinguishes an invalid empty archive from a valid no-op caused
  by stale filters, and filtering to no results no longer reports an error.
- File download deduplication during resume is now an explicit database
  controller option instead of depending on the command name.
- Edge client setup is restricted to `xoxc-` client tokens, avoiding failures
  with token types that cannot use Slack Edge APIs.
- Fixed several TUI regressions: shared Huh keymap state, config checker pane
  sizing, boolean toggles, number-key navigation, date picker polish, and
  scrollable wizard help sizing.

## v4.3.0

### New Features

- **`slackdump tools merge`**: merge one or more Slackdump sources (archives,
  exports, or databases) from the same workspace into an existing database
  archive.  Pass `-check` to verify compatibility without modifying the target,
  `-files=false` to skip file attachments, or `-avatars=false` to skip user
  avatars.  Merge does not deduplicate — run `slackdump tools dedupe` on the
  result if sources overlap.

- **`slackdump tools cleanup`**: remove residual rows that belong to unfinished
  database sessions.  Run without flags to preview, add `-execute` to commit the
  removal.

- **`slackdump tools dedupe`**: remove identical duplicate messages, users,
  channels, channel users, and files introduced by resume look-back overlap.
  Run without flags to preview, add `-execute` to commit.

- **`-dm-mode` flag for `slackdump convert`**: controls how 1:1 DM channels are
  serialised into `dms.json` during export conversion.  `single` (default)
  preserves the historic single-user layout; `multi` uses the observed IM
  membership list, which is the correct choice when converting a merged
  multi-user archive.

### Bug Fixes

- Fixed a regression in user ordering during export conversion.
- Fixed range copy bug, DM member assignment, and SQLite variable limit
  in migration logic (contributed by Fizmatik).
- Improved FILE-type attachment deduplication matching.
- `slackdump resume` now returns a clear error when the target database does
  not exist instead of silently creating an empty one.
- `slackdump resume` now returns a clear error when the target archive contains
  no sessions.

## v4.1.0

### New Features

- **MCP Server** (`slackdump mcp`): a read-only Model Context Protocol server
  for querying Slackdump archives with AI agents (Claude, GitHub Copilot,
  OpenCode, etc.).  Supports both **stdio** and **HTTP** transports.  Available
  tools: `load_source`, `list_channels`, `get_channel`, `list_users`,
  `get_messages`, `get_thread`, `get_workspace_info`, and `command_help`.

- **Auto-updater** (`slackdump tools update`): checks for a newer release on
  GitHub and optionally installs it.  Pass `-auto` to update without prompts.
  Marked experimental; supports brew, apt, pacman, and direct binary replacement.

- **`-fail-hard` flag**: opt in to hard-failing on non-critical per-channel
  errors (e.g. `not_in_channel`, `channel_not_found`) across `archive`,
  `export`, and `dump`.  By default these errors are skipped and logged.

- **`-member-only` in `list channels`**: the `-member-only` flag is now
  respected by `slackdump list channels` in addition to `archive`.

- **QR code input size override**: the maximum size of the QR code image paste
  field can be tuned via the `QR_CODE_SIZE` environment variable for workspaces
  that produce unusually large QR images.

### Bug Fixes

- Enterprise channel filtering: fixed incorrect channel filtering that could
  silently drop channels in Enterprise Grid workspaces.

- `not_in_channel` no longer aborts a full-workspace archive; the channel is
  skipped and the run continues (see also `-fail-hard` above).

- `IsMember` logic now falls back to the `C`-prefix heuristic for channels
  where the membership field is absent, fixing missing channels in
  `--member-only` runs.

## v4.0.0

- New channel type filtering via `--chan-types` and wizard multi-select, wired through list/archive/export/resume flows.
- Optional custom profile field labels with `--custom-labels`, including UI support; uses a new user profile fetch path.
- Channel type constants now align with Slack string values; channel retrieval defaults to all types when none specified.
- Listing commands now report empty results early and expose list sizes; added tests for list length helpers.
- Internal stream/control updates for custom user profile fetching, plus expanded mocks and tests.
- Safer enum String() methods guard against negative values across generated stringers.
- License switch from GPLv3 to AGPLv3.
- Better handling of cancellation in various packages.

## v3.1.0

- Filenames in Slack Export are dated in the America/Los\_Angeles timezone to
  align with the Slack export format;
- 5x faster conversion to Slack export, when using database backend, compared to
  the chunk file backend.
- backend for export, archive and dump formats is changed to database;
- archive and search formats is changed to database;
- universal converter to export for any other format.

## v3.0.0

Gist:
- 2.6x dump speed improvement on channels with threads;
- Support for enterprise workspaces;
- json logging on demand;
- new structured CLI;
- improved TUI for the wizardry with bells and whistles;
- multiple workspaces with ability to switch between them without `-auth-reset`;
- api limits configuration files;
- uninstallation tool;
- slackdump system information tool;
- pgp encryption for traces (under tools);
- search results archival;

### New Archive format

Consider using the new `archive` command to save your workspace data.  You can read about
it in the `slackdump help archive` command and the format it produces in the
`slackdump help chunk` command.

### Viewer

Slackdump V3 introduces a viewer for exported data.  To view the exported data, run:
```
slackdump view <export file or directory>
```

NOTE: search results are not supported by the viewer yet.


### Breaking changes

- `-download` flag renamed to `-files` and is set to "true" by default;
- `-r` flag that allowed to generate text files was replaced by
  `slackdump format` command.

### New features

- Completely rewritten CLI, based on `go` command source code (see
  [Licenses][1]);
- Default API limits can be overridden with configuration file (use
  `-config <file>`);
- Slack Workspaces:
    - Slackdump remembers credentials for multiple Slack Workspaces;
    - It is possible to select the "_Current_" Workspace using the
      `workspace select` command;
    - The "_Current_" workspace can be overridden by providing the `-w <name>`
      flag.
- Slackdump `archive` mode allows to dump the entire workspace into a directory
  of chunk files.
- Slackdump `convert` mode allows to convert chunk files into other formats,
  such as Slack export format, or Slackdump format.

### Changes

- Default output location (**BASE_LOC** environment variable), if not set by the
  user, defaults to the ZIP file "slackdump\_YYYYMMDD\_HHmmSS.zip", where
  `YYYYMMDD` is the current date (for example `20221103`) and `HHmmSS` is the
  current time with seconds (for example `185803`);
- To reset all authentication data (similar to old `-auth-reset`), run
  `slackdump workspace delete -a -y` where `-a` is for "all" and `-y` to
  answer "yes" to all questions;
- Flag `-user-cache-file` was removed.
- Slackdump does not cache users on each startup, to speed up execution, it
  users lazy caching. For example, when the list command is requested.  The
  user cache behaviour can still be controlled by `-no-user-cache` and
  `-user-cache-retention` flags.


## Library changes in v3.0+

### Slackdump Core

- `Options` reorganised, API limits are extracted into a Limits variable. Tier
  limits are extracted to TierLimits, and are accessible via `Limits.Tier2` and
  `Limits.Tier3` variables. Requests limits are accessible via
  `Limits.Request`.
- `Session.SetFS` method is removed, set the filesystem in `Options.Filesystem`.
- Introduced `Close()` interface method on `fsadapter.FS`.  `fsadapter.Close` is
  removed.

### Licenses

- `./cmd/internal/golang` is BSD licensed.
- Slackdump is AGPL-3 licensed.

[1]: #licenses
