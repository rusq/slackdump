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

package viewer

import (
	"fmt"
	"strings"

	emj "github.com/enescakir/emoji"
	"github.com/rusq/slack"

	"github.com/rusq/slackdump/v4/internal/structures"
)

// reactionView is a single emoji reaction prepared for rendering.
type reactionView struct {
	Emoji string // unicode emoji, or ":name:" if there's no unicode equivalent
	Count int
	Title string // who reacted
}

// reactions returns the reactions to the message m in the order in which Slack
// returned them.
func (v *Viewer) reactions(m slack.Message) []reactionView {
	rr := make([]reactionView, 0, len(m.Reactions))
	for _, r := range m.Reactions {
		rr = append(rr, reactionView{
			Emoji: reactionEmoji(r.Name),
			Count: r.Count,
			Title: v.reactionTitle(r),
		})
	}
	return rr
}

// reactionTitle describes who reacted, i.e. "Ada, Bob reacted with :tada:".
// Slack may return fewer users than the reaction count, the rest are reported
// as a number.
func (v *Viewer) reactionTitle(r slack.ItemReaction) string {
	names := make([]string, 0, len(r.Users))
	for _, id := range r.Users {
		names = append(names, structures.NVL(v.um.DisplayName(id), id))
	}
	who := strings.Join(names, ", ")
	if more := r.Count - len(names); more > 0 {
		if who == "" {
			who = fmt.Sprintf("%d", more)
		} else {
			who = fmt.Sprintf("%s and %d more", who, more)
		}
	}
	return fmt.Sprintf("%s reacted with :%s:", who, r.Name)
}

// skinTones maps Slack skin tone names to Unicode emoji modifiers.
var skinTones = map[string]rune{
	"skin-tone-2": '\U0001F3FB',
	"skin-tone-3": '\U0001F3FC',
	"skin-tone-4": '\U0001F3FD',
	"skin-tone-5": '\U0001F3FE',
	"skin-tone-6": '\U0001F3FF',
}

//go:generate go run gen_slackemoji.go

// reactionEmoji returns the unicode emoji for the Slack reaction name, which may
// have a skin tone suffix, i.e. "+1::skin-tone-2".  Names that have no unicode
// equivalent, such as custom workspace emojis, are returned as ":name:".
func reactionEmoji(name string) string {
	base, tone, _ := strings.Cut(name, "::")
	code, ok := slackEmoji[base]
	if !ok {
		code, ok = emj.Find(":" + base + ":")
	}
	if !ok {
		return ":" + name + ":"
	}
	modifier, ok := skinTones[tone]
	if !ok {
		return code
	}
	// The modifier follows the first code point, and replaces the variation
	// selector, if there is one.
	const variationSelector = '\uFE0F'
	rr := []rune(code)
	rest := strings.TrimPrefix(string(rr[1:]), string(variationSelector))
	return string(rr[0]) + string(modifier) + rest
}
