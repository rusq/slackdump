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
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"github.com/rusq/osenv/v2"

	"github.com/rusq/slackdump/v4"
	"github.com/rusq/slackdump/v4/internal/network"
)

const (
	filenameLayout = "20060102_150405"
)

var (
	TraceFile      string
	LogFile        string
	UseJSONHandler bool
	Verbose        bool

	Output     string
	ConfigFile string
	Workspace  string

	Limits = network.DefLimits

	ForceEnterprise bool
	MachineIDOvr    string // Machine ID override
	NoEncryption    bool   // disable encryption

	MemberOnly          bool
	OnlyChannelUsers    bool
	IncludeCustomLabels bool // Requests labels for user custom fields, use with caution due to request throttling.
	// ChannelTypes lists channel types to fetch.
	ChannelTypes = slackChanTypes(slackdump.AllChanTypes)
	// FailOnNonCritical enables hard fail on non-critical errors, such as
	// "channel not found", or "user not in channel". By default it is
	// disabled.
	FailOnNonCritical bool

	WithFiles   bool
	WithAvatars bool
	RecordFiles bool // record file chunks in chunk files.
	SavedItems  bool // also fetch the current user's "Later" (Saved) items.

	// Oldest is the default timestamp of the oldest message to fetch, that is
	// used by the dump and export commands.
	Oldest = TimeValue(time.Time{})
	// Latest is the default timestamp of the newest message to fetch, that is
	// used by the dump and export commands.  It is set to an exact value
	// for the dump to be consistent.
	Latest = TimeValue(time.Now())

	LocalCacheDir      string
	UserCacheRetention time.Duration
	NoUserCache        bool
	NoChunkCache       bool
	UseChunkFiles      bool // Use chunk files for storage, instead of sqlite database.

	Log *slog.Logger = slog.Default()
	// LoadSecrets is a flag that indicates whether to load secrets from the
	// environment variables.
	LoadSecrets bool

	YesMan bool // if true, all questions are answered with "yes"

	Version BuildInfo // version propagated by main package.
)

var builtinConsole bool
var builtinConsoleFlags int
var builtinConsolePrefix string

func init() {
	originalHandler := slog.Default().Handler()
	enableLogColors(os.Getenv("NOCOLOR"))
	builtinConsole = slog.Default().Handler() == originalHandler
	builtinConsoleFlags, builtinConsolePrefix = log.Flags(), log.Prefix()
}

// SetConsoleWriter redirects the console log output, coloured or not, to w.
// Both [Log] and the default slog logger follow, because they share the
// console handler set up at startup.
func SetConsoleWriter(w io.Writer) {
	if builtinConsole {
		// Go's default slog handler writes through the standard logger.
		log.SetOutput(w)
		return
	}
	pterm.DefaultLogger.Writer = w
}

// ConsoleLogHandler creates an independent Info-level handler with the
// original console style, writing to w instead of the global logger's writer.
func ConsoleLogHandler(w io.Writer) slog.Handler {
	if builtinConsole {
		return &plainConsoleHandler{logger: log.New(w, builtinConsolePrefix, builtinConsoleFlags)}
	}
	l := pterm.DefaultLogger.WithWriter(w)
	l.Level = pterm.LogLevelInfo
	return pterm.NewSlogHandler(l)
}

// plainConsoleHandler uses an independent standard logger so the original
// no-color prefix and timestamp remain intact without recursion via slog.  It
// prints records like Go's default handler: "LEVEL message key=value ...".
type plainConsoleHandler struct {
	logger *log.Logger
	ops    []func(slog.Handler) slog.Handler // WithAttrs/WithGroup, in order
}

func (h *plainConsoleHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}

func (h *plainConsoleHandler) Handle(ctx context.Context, record slog.Record) error {
	var attrs strings.Builder
	var th slog.Handler = slog.NewTextHandler(&attrs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
				return slog.Attr{}
			}
			return a
		},
	})
	for _, op := range h.ops {
		th = op(th)
	}
	if err := th.Handle(ctx, record); err != nil {
		return err
	}
	line := record.Level.String() + " " + record.Message
	if s := strings.TrimSpace(attrs.String()); s != "" {
		line += " " + s
	}
	return h.logger.Output(2, line)
}

func (h *plainConsoleHandler) with(op func(slog.Handler) slog.Handler) *plainConsoleHandler {
	return &plainConsoleHandler{logger: h.logger, ops: append(h.ops[:len(h.ops):len(h.ops)], op)}
}

func (h *plainConsoleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return h.with(func(next slog.Handler) slog.Handler { return next.WithAttrs(attrs) })
}

func (h *plainConsoleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return h.with(func(next slog.Handler) slog.Handler { return next.WithGroup(name) })
}

func enableLogColors(strNocolor string) {
	nocolor, err := strconv.ParseBool(strNocolor)
	if err == nil && nocolor {
		// skip enabling color
		return
	}
	pterm.DefaultLogger.Writer = os.Stderr
	handler := pterm.NewSlogHandler(&pterm.DefaultLogger)
	sl := slog.New(handler)
	Log = sl
	slog.SetDefault(sl)
}

func SetDebugLevel() {
	slog.SetLogLoggerLevel(slog.LevelDebug)
	pterm.DefaultLogger.Level = pterm.LogLevelDebug
}

type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

var (
	// ErrVerUnknown indicates that this is either a development build or
	// version is not set.
	ErrVerUnknown = errors.New("version unknown")
	// ErrDateUknown indicates that the date is either not set or unknown.
	ErrDateUnknown = errors.New("unknown date")
)

// Normalised returns the normalised BuildInfo:
// - version has v prefix
// - Build is in 2006-01-02 15:04:05Z format.
// - commit is unchanged, so may be "Homebrew"
// It will return ErrVerUknown if version is unknown (i.e. unreleased).
func (b BuildInfo) Normalised() (BuildInfo, error) {
	const defaultLayoutIdx = 0
	var knownDateLayouts = []string{
		"2006-01-02 15:04:05Z", // make (default)
		"2006-01-02T15:04:05Z", // homebrew
	}
	var nrm BuildInfo
	if !b.IsReleased() {
		return nrm, ErrVerUnknown
	}
	nrm.Commit = b.Commit
	if !strings.HasPrefix(strings.ToUpper(b.Version), "V") {
		nrm.Version = "v" + b.Version
	} else {
		// normalise capital V to lowercase v
		nrm.Version = "v" + b.Version[1:]
	}
	if b.Date == "" || b.Date == "unknown" {
		return nrm, ErrDateUnknown
	}
	// try parsing Homebrew string
	for _, layout := range knownDateLayouts {
		if dt, err := time.Parse(layout, b.Date); err == nil {
			nrm.Date = dt.Format(knownDateLayouts[defaultLayoutIdx])
			return nrm, nil
		}
	}
	return nrm, ErrDateUnknown
}

func (b BuildInfo) String() string {
	return fmt.Sprintf("Slackdump %s (commit: %s) built on: %s", b.Version, b.Commit, b.Date)
}

var versionRe = regexp.MustCompile(`^(?P<major>0|[1-9]\d*)\.(?P<minor>0|[1-9]\d*)\.(?P<patch>0|[1-9]\d*)(?:-(?P<prerelease>(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+(?P<buildmetadata>[0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

func (b BuildInfo) IsReleased() bool {
	// Check if version starts with 'v' or 'V' and is not "unknown"
	if b.Version == "unknown" {
		return false
	}
	// Validate semantic versioning format: v[0-9]+.[0-9]+.[0-9]+ (with optional suffix)
	// This ensures we don't accept versions like "vdev", "valpha", "vtest", etc.
	versionWithoutPrefix := strings.TrimPrefix(strings.TrimPrefix(b.Version, "v"), "V")

	// Check if it starts with a digit (basic validation for semantic versioning)
	if len(versionWithoutPrefix) == 0 {
		return false
	}

	return versionRe.MatchString(versionWithoutPrefix)
}

type FlagMask uint32

const (
	DefaultFlags  FlagMask = 0
	OmitAuthFlags FlagMask = 1 << iota
	OmitWithFilesFlag
	OmitConfigFlag
	OmitOutputFlag
	OmitCacheDir
	OmitWorkspaceFlag
	OmitUserCacheFlag
	OmitTimeframeFlag
	OmitChunkCacheFlag
	OmitCustomUserFlags
	OmitRecordFilesFlag
	OmitWithAvatarsFlag
	OmitChunkFileMode
	OmitYesManFlag
	OmitChannelTypesFlag
	OmitMemberOnlyFlag
	OmitSavedItemsFlag

	OmitAll = OmitConfigFlag |
		OmitWithFilesFlag |
		OmitOutputFlag |
		OmitCacheDir |
		OmitWorkspaceFlag |
		OmitAuthFlags |
		OmitUserCacheFlag |
		OmitTimeframeFlag |
		OmitChunkCacheFlag |
		OmitCustomUserFlags |
		OmitRecordFilesFlag |
		OmitWithAvatarsFlag |
		OmitChunkFileMode |
		OmitYesManFlag |
		OmitMemberOnlyFlag |
		OmitChannelTypesFlag |
		OmitSavedItemsFlag
)

// SetBaseFlags registers the base flags selected by mask on fs, bound to the
// package-level configuration variables.  Registering a flag writes its default
// into the variable, so it must be called once per flag set, before parsing.
func SetBaseFlags(fs *flag.FlagSet, mask FlagMask) {
	setBaseFlags(baseFlagBinder{fs: fs}, mask)
}

// BaseFlagsUsage registers the base flags selected by mask on fs for display
// only (for example, PrintDefaults).  The flags are bound to throwaway
// variables, so the package-level configuration is not modified, and it is
// safe to call while the program is running.
func BaseFlagsUsage(fs *flag.FlagSet, mask FlagMask) {
	setBaseFlags(baseFlagBinder{fs: fs, detached: true}, mask)
}

// baseFlagBinder registers flags on fs.  If detached is set, flags are bound
// to new variables instead of the ones passed in, leaving those untouched.
type baseFlagBinder struct {
	fs       *flag.FlagSet
	detached bool
}

func (b baseFlagBinder) StringVar(p *string, name string, value string, usage string) {
	if b.detached {
		p = new(string)
	}
	b.fs.StringVar(p, name, value, usage)
}

func (b baseFlagBinder) BoolVar(p *bool, name string, value bool, usage string) {
	if b.detached {
		p = new(bool)
	}
	b.fs.BoolVar(p, name, value, usage)
}

func (b baseFlagBinder) DurationVar(p *time.Duration, name string, value time.Duration, usage string) {
	if b.detached {
		p = new(time.Duration)
	}
	b.fs.DurationVar(p, name, value, usage)
}

// Var registers value as is: [flag.FlagSet.Var] only reads it (to record
// the default), so this is safe in detached mode as well.
func (b baseFlagBinder) Var(value flag.Value, name string, usage string) {
	b.fs.Var(value, name, usage)
}

func setBaseFlags(fs baseFlagBinder, mask FlagMask) {
	setDevFlags(fs, mask) // no op if not in dev mode.
	fs.StringVar(&TraceFile, "trace", os.Getenv("TRACE_FILE"), "trace `filename`")
	fs.StringVar(&LogFile, "log", os.Getenv("LOG_FILE"), "log `file`, if not specified, messages are printed to STDERR")
	fs.BoolVar(&UseJSONHandler, "log-json", osenv.Value("JSON_LOG", false), "log in JSON format")
	fs.BoolVar(&Verbose, "v", osenv.Value("DEBUG", false), "verbose messages")

	if mask&OmitAuthFlags == 0 {
		fs.BoolVar(&ForceEnterprise, "enterprise", false, "enable Enterprise module, you need to specify this option if you're using Slack Enterprise Grid")
		fs.BoolVar(&LoadSecrets, "load-env", false, "load secrets from the environment, .env, .env.txt or secrets.txt file")
	}
	if mask&OmitAuthFlags == 0 || mask&OmitCacheDir == 0 {
		// machine-id flag will be automatically enabled if auth flags or cache dir flags are enabled.
		fs.StringVar(&MachineIDOvr, "machine-id", osenv.Secret("MACHINE_ID_OVERRIDE", ""), "override the machine ID for encryption")
		fs.BoolVar(&NoEncryption, "no-encryption", osenv.Value("DISABLE_ENCRYPTION", false), "disable encryption for cache and credential files")
	}
	if mask&OmitWithFilesFlag == 0 {
		fs.BoolVar(&WithFiles, "files", true, "enables file attachments download (to disable, specify: -files=false)")
		if mask&OmitRecordFilesFlag == 0 {
			fs.BoolVar(&RecordFiles, "files-rec", false, "include file chunks in chunk files")
		}
	}
	if mask&OmitSavedItemsFlag == 0 {
		fs.BoolVar(&SavedItems, "saved", false, "also fetch the current user's \"Later\" (Saved) items")
	}
	if mask&OmitWithAvatarsFlag == 0 {
		fs.BoolVar(&WithAvatars, "avatars", false, "enables user avatar download (placed in __avatars directory)")
	}
	if mask&OmitConfigFlag == 0 {
		fs.StringVar(&ConfigFile, "api-config", "", "configuration `file` with Slack API limits overrides.\nYou can generate one with default values with 'slackdump config new`")
	}
	if mask&OmitOutputFlag == 0 {
		base := fmt.Sprintf("slackdump_%s.zip", time.Now().Format(filenameLayout))
		fs.StringVar(&Output, "o", osenv.Value("BASE_LOC", base), "a `location` (a directory or a ZIP file) on the local disk to save\ndownloaded files to.")
	}
	if mask&OmitCacheDir == 0 {
		fs.StringVar(&LocalCacheDir, "cache-dir", osenv.Value("CACHE_DIR", CacheDir()), "cache `directory` location\n")
	} else if !fs.detached {
		// If the OmitCacheDir is specified, then the CacheDir will end up being
		// the default value, which is "". Therefore, we need to init the
		// cache directory.
		LocalCacheDir = CacheDir()
	}
	if mask&OmitWorkspaceFlag == 0 {
		fs.StringVar(&Workspace, "workspace", osenv.Value("SLACK_WORKSPACE", ""), "Slack workspace override (if not specified, the \"current\" workspace is used)")
	}
	if mask&OmitUserCacheFlag == 0 {
		fs.BoolVar(&NoUserCache, "no-user-cache", false, "disable user cache (file cache)")
		fs.DurationVar(&UserCacheRetention, "user-cache-retention", 60*time.Minute, "user cache retention duration.  After this time, the cache is considered stale and will be refreshed.")
	}
	if mask&OmitChunkCacheFlag == 0 {
		// ChunkCache can decrease the time of conversion for the archives
		// with large channels.  Caching is pretty useless for small archives.
		fs.BoolVar(&NoChunkCache, "no-chunk-cache", false, "disable chunk cache (uses temporary directory)")
	}
	if mask&OmitTimeframeFlag == 0 {
		fs.Var(&Oldest, "time-from", "timestamp of the oldest message to fetch (UTC timezone, `YYYY-MM-DDTHH:MM:SS`)")
		fs.Var(&Latest, "time-to", "timestamp of the newest message to fetch (UTC timezone, `YYYY-MM-DDTHH:MM:SS`)")
	}
	if mask&OmitMemberOnlyFlag == 0 {
		fs.BoolVar(&MemberOnly, "member-only", false, "export only channels, which the current user belongs to (if no channels are specified)")
	}
	if mask&OmitCustomUserFlags == 0 {
		fs.BoolVar(&OnlyChannelUsers, "channel-users", false, "export only users involved in the channel, and skip fetching of all users")
		fs.BoolVar(&IncludeCustomLabels, "custom-labels", false, "request user's custom fields labels, may result in requests being throttled hard")
	}
	if mask&OmitChunkFileMode == 0 {
		fs.BoolVar(&UseChunkFiles, "legacy", false, "DEPRECATED (removed in "+LegacyRemovalVersion+"): use chunk files for data storage instead of sqlite database (incompatible with resuming)")
	}
	if mask&OmitYesManFlag == 0 {
		fs.BoolVar(&YesMan, "y", osenv.Value("YES_MAN", false), "answer yes to all questions")
	}
	if mask&OmitChannelTypesFlag == 0 {
		fs.Var(&ChannelTypes, "chan-types", "filter channel types")
		fs.BoolVar(&FailOnNonCritical, "fail-hard", false, "fail hard on non-critical channel fetch errors")
	}
}
