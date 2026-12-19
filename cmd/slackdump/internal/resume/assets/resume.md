# Resume command

Resume allows to continue the archive where you left off.

It may be useful in the following situations:
- Slackdump crashed or was interrupted;
- You want to add data to an existing archive.

Please note that archive must be in database format (default for "archive"
command).

### Resuming Export, Chunk, or Dump formats.
If you want to resume a Slack Export, Chunk, or dump formats, follow these
steps:

1. Convert it to database format first:
    
   ```plaintext
   slackdump convert -format database <your-export .zip or directory>
   ```

   This will create a new directory with Slackdump database, i.e.
   `slackdump_20241231_150405`.
2. Resume the archive:

   ```plaintext
   slackdump resume slackdump_20241231_150405
   ```

   This will continue the archive where you left off.
3. When Slackdump finishes, the archive will be updated with the
   latest data.  Convert it back to the desired format:
   ```bash
   slackdump convert -format <your-format> slackdump_20241231_150405
   ```

### Where each channel starts.

Resume works out a start time for each channel from the archive itself, not
from the date of the last run: it takes the newest message stored from that
channel's history and subtracts `-lookback` (one week by default). With
`-threads`, each stored thread starts the same way, from its newest stored
reply. Messages at the start time itself are not fetched again.

The start only moves forward when a channel gets new messages. A channel whose
last message was on 15 October 2016 is fetched from 8 October 2016 on every
run, so each run requests that week's messages again, along with the threads
that start in it. On an archive with many dormant channels, this adds API
calls and rate-limit waits to every run, and stores duplicate rows (see
`-dedupe` below).

`-time-from` does not change a stored start, even when it is later. It applies
only to channels without one: channels found with `-refresh`, and channels
named on the command line. Naming a channel replaces its stored start, so give
the date with it if you need one, for example `C123,2024-01-01`. `-time-to`
applies to all channels.

To cut the cost of dormant channels, use `-skip-stale-channels` (see "Skipping
stale entities" below), which skips them before any API call. A shorter
`-lookback` reduces the window re-fetched for every channel, but edits to
messages before the window, and new threads on them, are then missed.

### Discovering new channels.

Use `-refresh` to discover additional channels while resuming an existing
archive. Add `-member-only` to skip newly discovered public channels that you
have not joined:

```plaintext
slackdump resume -refresh -member-only <archive>
```

The membership filter applies to newly discovered channels. Channels already
in the resume list are still processed, even if you are no longer a member.

Exclusions still apply with `-refresh`.  If they remove every channel from the
resume list, `-refresh` continues with the discovered channels minus the
excluded ones; without `-refresh`, Slackdump stops with a "nothing to do"
error.

### Deduplicating resume overlap.

Resume uses a lookback window to avoid missing edits, replies, and other
late-arriving changes. This can re-fetch unchanged entities that are already in
the archive. Use `-dedupe` to remove identical duplicate messages, users,
channels, channel users, files, and now-empty chunks after a successful resume:

```plaintext
slackdump resume -dedupe slackdump_20241231_150405
```

Deduplication runs only after resume finishes successfully. If it stops partway
through a large archive, run `slackdump tools dedupe -execute <archive>` to
continue from the last committed batch. Starting another backup can invalidate
that checkpoint. To preview the remaining work, use `slackdump tools dedupe`.

### Skipping complete threads.

When `-threads` is enabled, resume normally re-fetches every known thread in
the lookback window. Use `-skip-complete-threads` to skip a thread when the
database already contains the parent message plus the number of replies
reported by Slack:

```plaintext
slackdump resume -threads -skip-complete-threads <archive>
```

This is faster for append-only archives, but it will not detect edits or
deletions inside a thread that already appears complete. Direct thread resume
items are still kept; the complete-thread check runs after the first successful
`conversations.replies` page so Slack's current `reply_count` is available.

### Skipping stale entities.

Long-lived archives accumulate channels and threads that have not received any
new activity for weeks or months. Resuming such archives spends most of its
wall-clock time fetching the first page of `conversations.replies` for
thread parents that will never get another reply, which also burns
rate-limit budget on `conversations.replies` and is the most common cause of
Slack 429 retries during resume.

`-skip-stale-threads` and `-skip-stale-channels` filter dormant entities out
of the entity list **before** any API call fires. Both flags accept an ISO
8601 duration (e.g. `p21d`, `p7d`, `p2w`) and default to disabled when not
set:

```plaintext
# Skip threads whose latest reply is older than 21 days; channels untouched.
slackdump resume -threads -skip-stale-threads p21d <archive>

# Skip dormant channels in addition. Pair with a periodic full-sweep run
# (e.g. a daily cron without the skip-stale flags) so dormant channels
# are still revisited and resurrections are surfaced.
slackdump resume -threads -skip-stale-threads p21d -skip-stale-channels p21d <archive>
```

The two flags are independent. Skipping stale **channels** is the more
aggressive trade because brand-new top-level messages in a skipped channel
will not be picked up until that channel is included again — pair with a
periodic full sweep. Skipping stale **threads** is conservative: dormant
thread parents are very unlikely to receive new replies, and a full sweep
will still catch them.
If stale filters skip every resume candidate, resume exits successfully as a
no-op before setting up a Slack API session.

__NOTE__: Resume is in beta and may not work as expected. Please report any
issues on GitHub.

Use `-progress` to show channel and thread progress on stderr. The panel appears once fetching starts and is redrawn every `-progress-interval` (default `5s`; it must be positive). Log messages, including Slack rate-limit notices, print as usual above the panel; the per-item `stream` messages it replaces are logged at debug level. With `-log`, the file receives the full log as usual, and messages at info level and above also appear on the terminal. `-log` must point to a file other than stderr, and `-log-json` needs such a file, as the log cannot share the terminal with the panel. When stderr is not a terminal, only a final summary is written at the end of the run.
