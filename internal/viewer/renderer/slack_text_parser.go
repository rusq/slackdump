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

package renderer

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/rusq/slack"
)

// mrkdwnRefRE matches the references that Slack puts in angle brackets:
// links, user, channel and special mentions.  Literal angle brackets in the
// message text are escaped by Slack.
var mrkdwnRefRE = regexp.MustCompile(`<([^<>]+)>`)

func (s *Slack) parseSlackMd(text string) string {
	// TODO parse legacy markdown
	return "<pre>" + s.renderRefs(text) + "</pre>"
}

// renderRefs converts the text of a message or a mrkdwn text object to HTML,
// see https://docs.slack.dev/messaging/formatting-message-text.  It renders
// links and mentions, the rest of the markup is left as is.
func (s *Slack) renderRefs(text string) string {
	var buf strings.Builder
	last := 0
	for _, loc := range mrkdwnRefRE.FindAllStringSubmatchIndex(text, -1) {
		buf.WriteString(reescape(text[last:loc[0]]))
		buf.WriteString(s.renderRef(text[loc[2]:loc[3]]))
		last = loc[1]
	}
	buf.WriteString(reescape(text[last:]))
	return buf.String()
}

// renderRef renders a single reference, ref is the text between the angle
// brackets.
func (s *Slack) renderRef(ref string) string {
	target, label, _ := strings.Cut(ref, "|")
	target, label = html.UnescapeString(target), html.UnescapeString(label)

	switch {
	case strings.HasPrefix(target, "@"):
		id := target[1:]
		name := label
		if u, ok := s.uu[id]; ok {
			name = u.Name
		}
		return s.renderMention("@", id, name, (*Routes).User)
	case strings.HasPrefix(target, "#"):
		id := target[1:]
		name := label
		if c, ok := s.cc[id]; ok {
			name = c.Name
		}
		return s.renderMention("#", id, name, (*Routes).Channel)
	case strings.HasPrefix(target, "!"):
		// <!here>, <!subteam^S123|@group>, <!date^...|fallback text>
		if label != "" {
			return escape(label)
		}
		return elStrong(rtseTypeClass[slack.RTSEBroadcast], "@"+escape(target[1:]))
	case strings.Contains(target, "://"), strings.HasPrefix(target, "mailto:"):
		if label == "" {
			label = target
		}
		if s.routes != nil {
			target = s.routes.RewriteSlackURL(target)
		}
		uri, ok := safeURL(target, false)
		if !ok {
			return escape(label)
		}
		return fmt.Sprintf(`<a href="%s">%s</a>`, escape(uri), escape(label))
	default:
		return "&lt;" + reescape(ref) + "&gt;"
	}
}

func (s *Slack) renderMention(prefix, id, name string, route func(*Routes, string) string) string {
	if name == "" {
		name = id
	}
	text := fmt.Sprintf("&lt;%s%s&gt;", prefix, escape(name))
	if s.routes == nil {
		return text
	}
	return fmt.Sprintf(`<a href="%s">%s</a>`, escape(route(s.routes, id)), text)
}

// reescape escapes the text that Slack has already escaped, without escaping
// it twice.
func reescape(s string) string {
	return escape(html.UnescapeString(s))
}
