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

package mcp

import (
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/cfg"
	"github.com/rusq/slackdump/v4/cmd/slackdump/internal/golang/base"
)

// setTestCommands replaces the slackdump command tree for the duration of
// the test.  It returns a regular command and a command that had its base
// flags registered already, as the command being run does.
func setTestCommands(t *testing.T) (plain, running *base.Command) {
	t.Helper()
	plain = &base.Command{
		UsageLine:  "slackdump plain [flags]",
		Short:      "plain command",
		FlagMask:   cfg.OmitCacheDir | cfg.OmitAuthFlags,
		PrintFlags: true,
	}
	plain.Flag.String("own", "own-default", "command's own flag")

	running = &base.Command{
		UsageLine:  "slackdump running [flags]",
		Short:      "running command",
		FlagMask:   cfg.OmitAll,
		PrintFlags: true,
	}
	running.Flag.String("listen", "127.0.0.1:1", "listen address")
	cfg.SetBaseFlags(&running.Flag, running.FlagMask)
	require.NoError(t, running.Flag.Parse([]string{"-listen", "0.0.0.0:2"}))

	sub := &base.Command{UsageLine: "slackdump plain sub", Short: "subcommand", FlagMask: cfg.OmitAll}
	plain.Commands = []*base.Command{sub}

	old := base.Slackdump.Commands
	base.Slackdump.Commands = []*base.Command{plain, running}
	t.Cleanup(func() { base.Slackdump.Commands = old })
	return plain, running
}

// setSentinels sets global configuration values that the tool must not touch.
func setSentinels(t *testing.T) {
	t.Helper()
	oldVerbose, oldLog, oldCache := cfg.Verbose, cfg.LogFile, cfg.LocalCacheDir
	t.Cleanup(func() {
		cfg.Verbose, cfg.LogFile, cfg.LocalCacheDir = oldVerbose, oldLog, oldCache
	})
	cfg.Verbose, cfg.LogFile, cfg.LocalCacheDir = true, "sentinel.log", "sentinel-cache"
}

func assertSentinels(t *testing.T) {
	t.Helper()
	assert.True(t, cfg.Verbose, "cfg.Verbose was reset")
	assert.Equal(t, "sentinel.log", cfg.LogFile, "cfg.LogFile was reset")
	assert.Equal(t, "sentinel-cache", cfg.LocalCacheDir, "cfg.LocalCacheDir was reset")
}

func callHelp(t *testing.T, command string) string {
	t.Helper()
	req := mcplib.CallToolRequest{}
	req.Params.Arguments = map[string]any{"command": command}
	var res *mcplib.CallToolResult
	require.NotPanics(t, func() {
		var err error
		res, err = handleCommandHelp(t.Context(), req)
		require.NoError(t, err)
	})
	require.NotNil(t, res)
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(mcplib.TextContent)
	require.True(t, ok)
	return tc.Text
}

func Test_handleCommandHelp(t *testing.T) {
	t.Run("empty command lists commands", func(t *testing.T) {
		setTestCommands(t)
		got := callHelp(t, "")
		assert.Contains(t, got, "plain command")
		assert.Contains(t, got, "running command")
	})
	t.Run("unknown command", func(t *testing.T) {
		setTestCommands(t)
		got := callHelp(t, "nope")
		assert.Contains(t, got, `Unknown command "nope"`)
	})
	t.Run("repeated call does not panic and gives the same output", func(t *testing.T) {
		// The default of -o has a timestamp: pin it, or the two calls may
		// straddle a second boundary.
		t.Setenv("BASE_LOC", "fixed.zip")
		plain, _ := setTestCommands(t)
		first := callHelp(t, "plain")
		second := callHelp(t, "plain")
		assert.Equal(t, first, second)
		assert.Contains(t, first, "-own")
		assert.Contains(t, first, "-trace")
		assert.Contains(t, first, "Subcommands:")
		// the command's own flag set must not get the base flags.
		assert.Nil(t, plain.Flag.Lookup("trace"))
	})
	t.Run("nested command", func(t *testing.T) {
		setTestCommands(t)
		got := callHelp(t, "plain sub")
		assert.Contains(t, got, "Command: slackdump plain sub")
	})
	t.Run("command with base flags already set", func(t *testing.T) {
		setTestCommands(t)
		got := callHelp(t, "running")
		assert.Contains(t, got, "-trace")
		assert.Contains(t, got, "-listen")
		// declared default, not the value from the command line.
		assert.Contains(t, got, `(default "127.0.0.1:1")`)
		assert.NotContains(t, got, "0.0.0.0:2")
	})
	t.Run("global configuration is not modified", func(t *testing.T) {
		setTestCommands(t)
		setSentinels(t)
		callHelp(t, "plain")
		callHelp(t, "running")
		assertSentinels(t)
	})
}
