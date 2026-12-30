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
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"runtime/trace"
	"strings"
	_ "time/tzdata" // load the timezone data

	"github.com/charmbracelet/huh"
	"github.com/joho/godotenv"

	_ "modernc.org/sqlite"

	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/apiconfig"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/archive"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/cfg"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/convertcmd"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/diag"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/dump"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/emoji"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/export"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/format"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/golang/base"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/golang/help"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/list"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/man"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/mcp"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/progress"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/resume"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/ui"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/view"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/wizard"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/workspace"
	"github.com/rusq/slackdump/v4/internal/osext"
)

func init() {
	base.Slackdump.Commands = []*base.Command{
		workspace.CmdWorkspace,
		archive.CmdArchive,
		export.CmdExport,
		dump.CmdDump,
		archive.CmdSearch,
		resume.CmdResume,
		convertcmd.CmdConvert,
		list.CmdList,
		emoji.CmdEmoji,
		diag.CmdDiag,
		apiconfig.CmdConfig,
		format.CmdFormat,
		view.CmdView,
		mcp.CmdMCP,
		wizard.CmdWizard,
		CmdVersion,

		man.Quickstart,
		man.WhatsNew,
		man.Syntax,
		man.Login,
		man.Chunk,
		man.Migration,
		man.Transfer,
		man.Troubleshooting,
	}
}

func main() {
	if osext.IsRoot() {
		slog.Warn("slackdump:  courageously running as root, hope you know what you're doing")
	}

	flag.Usage = base.Usage
	flag.Parse()

	if printVersion(flag.Args()) {
		fmt.Println(cfg.Version)
	}

	args := flag.Args()
	if len(args) < 1 {
		if !osext.IsInteractive() {
			base.Usage()
			// Usage terminates the program.
		}

		next, err := whatDo()
		if err != nil {
			log.Fatal(err)
		}
		switch next {
		case choiceExit:
			return
		case choiceWizard:
			args = append(args, "wiz")
		case choiceHelp:
			fallthrough
		default:
			base.Usage()
		}
	}
	base.CmdName = args[0]
	if args[0] == "help" {
		help.Help(os.Stdout, args[1:])
		return
	}

BigCmdLoop:
	for bigCmd := base.Slackdump; ; {
		for _, cmd := range bigCmd.Commands {
			if cmd.Name() != args[0] {
				continue
			}
			if len(cmd.Commands) > 0 {
				bigCmd = cmd
				args = args[1:]
				if len(args) == 0 {
					help.PrintUsage(os.Stderr, bigCmd)
					base.SetExitStatus(base.SHelpRequested)
					base.Exit()
				}
				if args[0] == "help" {
					help.Help(os.Stdout, append(strings.Split(base.CmdName, " "), args[1:]...))
					return
				}
				base.CmdName += " " + args[0]
				continue BigCmdLoop
			}
			if !cmd.Runnable() {
				continue
			}
			if err := invoke(cmd, args); err != nil {
				if errors.Is(err, context.Canceled) {
					slog.Info("operation cancelled")
				} else {
					msg := fmt.Sprintf("%03[1]d (%[1]s): %[2]s.", base.ExitStatus(), err)
					slog.Error(msg)
				}
			}
			base.Exit()
			return
		}
		helpArg := ""
		if i := strings.LastIndex(base.CmdName, " "); i >= 0 {
			helpArg = " " + base.CmdName[:i]
		}
		fmt.Fprintf(os.Stderr, "slackdump %s: unknown command\nRun 'slackdump help%s' for usage.\n", base.CmdName, helpArg)
		base.SetExitStatus(base.SInvalidParameters)
		base.Exit()
	}
}

func init() {
	base.Usage = mainUsage
}

func mainUsage() {
	help.PrintUsage(os.Stderr, base.Slackdump)
	os.Exit(2)
}

func invoke(cmd *base.Command, args []string) error {
	if cmd.CustomFlags {
		args = args[1:]
	} else {
		var err error
		args, err = parseFlags(cmd, args)
		if err != nil {
			return err
		}
	}
	if cfg.LoadSecrets {
		// load secrets only if we're told to.
		loadSecrets(secretFiles)
	} else {
		if os.Getenv("SLACK_TOKEN") != "" {
			log.Println("warning: SLACK_TOKEN is set in the environment, but not used, run with -env flag to use it")
		}
	}

	// maybe start trace
	traceStop := initTrace(cfg.TraceFile)
	base.AtExit(traceStop)
	initDebug()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	ctx, task := trace.NewTask(ctx, "command")
	defer task.End()

	// progress must be set up before logging: its panel owns the console.
	var console io.Writer
	if reporter, err := startProgress(cmd); err != nil {
		base.SetExitStatus(base.SInvalidParameters)
		return err
	} else if reporter != nil {
		// registered before initLog, so it stops before the log file closes.
		base.AtExit(reporter.Stop)
		ctx = reporter.WithContext(ctx)
		console = reporter.Writer()
	}

	// initialise default logging.
	if lg, err := initLog(cfg.LogFile, cfg.UseJSONHandler, cfg.Verbose, console); err != nil {
		base.SetExitStatus(base.SInitializationError)
		return err
	} else {
		lg.With("command", cmd.Name())
		cfg.Log = lg
	}

	if cmd.RequireAuth {
		trace.Logf(ctx, "invoke", "command %s requires auth", cmd.Name())
		var err error
		ctx, err = workspace.CurrentOrNewProviderCtx(ctx)
		if err != nil {
			base.SetExitStatus(base.SAuthError)
			return fmt.Errorf("auth error: %w", err)
		}
	}
	trace.Log(ctx, "command", fmt.Sprint("Running ", cmd.Name(), " command"))
	return cmd.Run(ctx, cmd, args)
}

// startProgress starts the progress reporter if the command has the progress
// flags and they are set.  It returns nil if progress is disabled.
func startProgress(cmd *base.Command) (*progress.Reporter, error) {
	pf, err := progress.FlagsFrom(&cmd.Flag)
	if err != nil {
		return nil, err
	}
	if err := pf.Validate(); err != nil {
		return nil, err
	}
	if !pf.Enabled {
		return nil, nil
	}
	if err := checkProgressLog(cfg.LogFile, cfg.UseJSONHandler); err != nil {
		return nil, err
	}
	return progress.New(os.Stderr, pf.Interval)
}

func parseFlags(cmd *base.Command, args []string) ([]string, error) {
	cfg.SetBaseFlags(&cmd.Flag, cmd.FlagMask)
	cmd.Flag.Usage = func() { cmd.Usage() }
	if err := cmd.Flag.Parse(args[1:]); err != nil {
		return nil, err
	}
	if cfg.ConfigFile == "" {
		return cmd.Flag.Args(), nil
	}

	// load the API limit configuration file.
	limits, err := apiconfig.Load(cfg.ConfigFile)
	if err != nil {
		return nil, err
	}
	if err := cfg.Limits.Apply(limits); err != nil {
		return nil, err
	}
	return cmd.Flag.Args(), nil
}

// secrets defines the names of the supported secret files that we load our
// secrets from.  Inexperienced Windows users might have bad experience trying
// to create .env file with the notepad as it will battle for having the
// "txt" extension.  Let it have it.
var secretFiles = []string{".env", ".env.txt", "secrets.txt"}

// loadSecrets load secrets from the files in secrets slice.
func loadSecrets(files []string) {
	for _, f := range files {
		_ = godotenv.Load(f)
	}
}

type choice string

// printVersion reports whether to print the version banner on startup.  It
// is skipped for "mcp": the stdio transport uses stdout for the protocol, and
// anything else printed there breaks clients.
func printVersion(args []string) bool {
	return len(args) == 0 || args[0] != mcp.CmdMCP.Name()
}

const (
	choiceHelp   choice = "Print help and exit"
	choiceWizard choice = "Run wizard"
	choiceExit   choice = "Exit"
)

func whatDo() (choice, error) {
	versionstr := cfg.Version.String()

	var ans choice
	err := huh.NewForm(huh.NewGroup(huh.NewSelect[choice]().
		Title(versionstr).
		Description("What would you like to do?").
		Options(
			huh.NewOption(string(choiceHelp), choiceHelp),
			huh.NewOption(string(choiceWizard), choiceWizard),
			huh.NewOption(string(choiceExit), choiceExit),
		).Value(&ans))).WithTheme(ui.HuhTheme()).WithKeyMap(ui.DefaultHuhKeymap()).Run()

	return ans, err
}
