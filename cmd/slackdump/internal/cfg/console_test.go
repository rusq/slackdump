package cfg

import (
	"bytes"
	"errors"
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/pterm/pterm"
	"github.com/stretchr/testify/assert"
)

func TestPlainConsoleHandler_Handle(t *testing.T) {
	var buf bytes.Buffer
	h := &plainConsoleHandler{logger: log.New(&buf, "", 0)}
	tests := []struct {
		name string
		log  func(*slog.Logger)
		want string
	}{
		{"message only", func(l *slog.Logger) { l.Warn("hello") }, "WARN hello\n"},
		{"record attributes", func(l *slog.Logger) { l.Warn("failed", "error", errors.New("wrapped cause")) }, "WARN failed error=\"wrapped cause\"\n"},
		{"bound attributes and groups", func(l *slog.Logger) {
			l.With("job", "x").WithGroup("stage").Error("boom", "channel", "C1")
		}, "ERROR boom job=x stage.channel=C1\n"},
		{"attributes named like built-ins inside a group", func(l *slog.Logger) {
			l.WithGroup("g").Info("hi", "msg", "inner")
		}, "INFO hi g.msg=inner\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()
			tt.log(slog.New(h))
			assert.Equal(t, tt.want, buf.String())
		})
	}
	t.Run("debug is disabled", func(t *testing.T) {
		assert.False(t, h.Enabled(t.Context(), slog.LevelDebug))
		assert.True(t, h.Enabled(t.Context(), slog.LevelInfo))
	})
}

func TestSetConsoleWriter(t *testing.T) {
	oldBuiltin, oldLogWriter, oldPterm := builtinConsole, log.Writer(), pterm.DefaultLogger.Writer
	t.Cleanup(func() {
		builtinConsole = oldBuiltin
		log.SetOutput(oldLogWriter)
		pterm.DefaultLogger.Writer = oldPterm
	})
	t.Run("builtin console", func(t *testing.T) {
		builtinConsole = true
		var buf bytes.Buffer
		SetConsoleWriter(&buf)
		log.Print("hello")
		assert.True(t, strings.HasSuffix(buf.String(), "hello\n"), buf.String())
	})
	t.Run("pterm console", func(t *testing.T) {
		builtinConsole = false
		var buf bytes.Buffer
		SetConsoleWriter(&buf)
		slog.New(pterm.NewSlogHandler(&pterm.DefaultLogger)).Warn("hello", "key", "value")
		assert.Contains(t, buf.String(), "hello")
		assert.Contains(t, buf.String(), "value")
	})
}

func TestConsoleLogHandler(t *testing.T) {
	oldBuiltin, oldLevel := builtinConsole, pterm.DefaultLogger.Level
	t.Cleanup(func() { builtinConsole = oldBuiltin; pterm.DefaultLogger.Level = oldLevel })
	for _, builtin := range []bool{true, false} {
		builtinConsole = builtin
		pterm.DefaultLogger.Level = pterm.LogLevelDebug // as with -v
		var buf bytes.Buffer
		l := slog.New(ConsoleLogHandler(&buf))
		l.Debug("hidden")
		l.Info("shown", "key", "value")
		assert.NotContains(t, buf.String(), "hidden", "builtin=%t", builtin)
		assert.Contains(t, buf.String(), "shown", "builtin=%t", builtin)
		assert.Contains(t, buf.String(), "value", "builtin=%t", builtin)
	}
}
