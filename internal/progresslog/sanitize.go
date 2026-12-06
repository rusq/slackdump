// Package progresslog has helpers for log text shown on the terminal.
package progresslog

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Sanitize removes terminal escapes and makes a message safe for one line.
func Sanitize(message string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			return ' '
		}
		return c
	}, ansi.Strip(message))
}
