# Archiving a Workspace

The `archive` command is the **recommended default** for backing up a Slack
workspace. It saves everything to a local SQLite database that can be queried
directly with SQL, viewed in the built-in browser viewer, or converted to other
formats later.

> [!WARNING]
> For Enterprise Workspaces, read the [Enterprise tips][enterprise.md] first!

## Basic Usage

```bash
# Archive the entire workspace (all channels the authenticated user can see)
slackdump archive

# Archive specific channels or DMs by ID or URL
slackdump archive C01234ABCDE C98765ZYXWV
slackdump archive https://myworkspace.slack.com/archives/C01234ABCDE

# Archive channels from a file (one ID per line)
slackdump archive @channels.txt
```

By default the database is written to
`slackdump_YYYYMMDD_HHMMSS/slackdump.sqlite`.

To choose a different output location:

```bash
slackdump archive -o /backups/myworkspace
```

## Why Use `archive` Instead of `export` or `dump`?

| Criteria | `archive` | `export` | `dump` |
|---|---|---|---|
| Format | SQLite database | Slack-compatible ZIP | Raw JSON |
| Speed | Fastest | Slower (conversion overhead) | Fast |
| Resumable | Yes (`slackdump resume`) | No | No |
| Queryable with SQL | Yes | No | No |
| Compatible with `slack-export-viewer` | Via `convert` | Yes | No |
| Suitable as source for conversion | Yes (master format) | — | — |

Tip: Use `archive` for ongoing backups. Convert to another format when you need
compatibility with a specific tool.

## Incremental Backups / Resume

If an archive run is interrupted, or you want to top it up with new messages
each day, use `slackdump resume`:

```bash
slackdump resume /backups/myworkspace
```

Resume reads the existing database to determine where each channel left off and
fetches messages from the channel's newest archived message, minus a lookback
window (`-lookback`, one week by default) that catches late edits and replies.
This is far faster than re-archiving from scratch. A channel with no new
messages is re-fetched from the same point on every run, and `-time-from`
applies only to channels without a stored start (new channels found with
`-refresh`, and channels named on the command line); see `slackdump help
resume` for details and for `-skip-stale-channels`.

See the [Troubleshooting](troubleshooting.md#resume--incremental-backups) page
if resume hangs or is unexpectedly slow.

## Selecting Which Channels to Archive

By default `archive` fetches every channel the authenticated user can access.
You can narrow this with several methods:

**Explicit channel IDs or URLs on the command line:**

```bash
slackdump archive C01234ABCDE DXXXXXXXX
```

**A file of channel IDs (`@file`):**

```
# channels.txt — one channel ID per line
C01234ABCDE
C98765ZYXWV
GABCDEFGHIJ
```

```bash
slackdump archive @channels.txt
```

To build this file, run `slackdump list channels -o channels.json`, then
extract the IDs with a tool like `jq`:

```bash
slackdump list channels -o channels.json
jq -r '.[].id' channels.json > channels.txt
```

**Only channels you are a member of:**

```bash
slackdump archive -member-only
```

**Filter by channel type:**

```bash
# Only public channels and private groups (exclude DMs)
slackdump archive -chan-types public_channel,private_channel
```

Available types: `public_channel`, `private_channel`, `im` (DMs), `mpim`
(group DMs).

## Date Range

Fetch only messages within a time window (timestamps in UTC):

```bash
slackdump archive -time-from 2024-01-01 -time-to 2024-12-31
```

The format is `YYYY-MM-DD` or `YYYY-MM-DDTHH:MM:SS`.

## File Attachments

File downloads are **enabled by default**. To disable:

```bash
slackdump archive -files=false
```

Downloaded files are placed in the `__uploads/` subdirectory of the output
location. User avatars are not downloaded by default; enable with `-avatars`.

## Canvas Discussions

Slack keeps Canvas comment threads in hidden conversations that are not part of
ordinary channel history. When you log in with a client token (`xoxc`, which
browser and manual logins produce), `archive` and `resume` also fetch these
comment threads, their replies, and attachments. `slackdump view` and
`slackdump convert -f html` show them next to the Canvas. Other sessions
archive normally, without Canvas discussions.

If a Canvas cannot be read, for example because you were not granted viewing
permission or it was deleted, Slackdump logs a warning with the reason and
continues.

## Key Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-o location` | auto-named  | Output directory |
| `-files` | `true` | Download file attachments |
| `-avatars` | `false` | Download user avatars |
| `-member-only` | `false` | Only channels the current user belongs to |
| `-chan-types` | all types | Comma-separated list of channel types to include |
| `-channel-users | false | Fetch only users seen in the conversations |
| `-time-from` | (oldest) | Start of date range (UTC) |
| `-time-to` | now | End of date range (UTC) |
| `-enterprise` | `false` | Enable Enterprise Grid mode |
| `-v` | `false` | Verbose output |
| `-y` | `false` | Answer yes to all prompts (non-interactive) |
| `-api-config <file>` | Built-in limits | Override Slack API limits. Generate a starting file with `slackdump config new api.toml`. |

Run `slackdump help archive` for the full flag list.

## Querying the Database

The SQLite database can be opened with any SQLite client, e.g.
[DB Browser for SQLite](https://sqlitebrowser.org/) or the `sqlite3` CLI:

```bash
sqlite3 /backups/myworkspace/slackdump.sqlite

# List all channels in the archive
SELECT id, name, is_channel, is_private FROM CHANNEL;

# Count messages per channel
SELECT channel_id, COUNT(*) AS msg_count
FROM MESSAGE
GROUP BY channel_id
ORDER BY msg_count DESC;

# Search message text
SELECT channel_id, ts, text FROM MESSAGE WHERE text LIKE '%incident%';
```

Key tables: `CHANNEL`, `MESSAGE`, `S_USER`, `FILE`, `SESSION`.

## Converting to Other Formats

Once you have a SQLite archive you can convert it to a Slack-compatible export
ZIP, dump format, or the chunk format:

```bash
# Convert to standard Slack export ZIP (compatible with slack-export-viewer)
slackdump convert -f export ./slackdump_20240101_000000

# Convert to dump format
slackdump convert -f dump ./slackdump_20240101_000000/slackdump.sqlite
```

See `slackdump help convert` for all format options.

## Migrating from `-legacy` Chunk Archives

The `-legacy` flag (chunk file storage) for `archive`, `dump` and `export` is
deprecated and will be removed in v4.7.0.  Slackdump logs a warning when it is
used.  For `dump` and `export`, just drop the flag: their output is the same.
To convert an existing chunk archive to the SQLite format:

```bash
slackdump convert -f database -o ./slackdump_migrated ./old_chunk_archive
```

## Viewing the Archive

```bash
slackdump view ./slackdump_20240101_000000
```

This starts a local web server and opens the archive in your browser. See the
[Troubleshooting](troubleshooting.md#built-in-viewer-slackdump-view) section
if the viewer returns 404 errors for attachments.
