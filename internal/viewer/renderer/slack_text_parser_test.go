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
	"html/template"
	"testing"

	"github.com/rusq/slack"
	"github.com/stretchr/testify/assert"
)

func TestSlack_renderRefs(t *testing.T) {
	s := NewSlack(
		template.New("base"),
		WithUsers(map[string]slack.User{"U1": {ID: "U1", Name: "ada"}}),
		WithChannels(map[string]slack.Channel{"C1": {GroupConversation: slack.GroupConversation{Name: "general"}}}),
	)
	tests := []struct {
		name string
		text string
		want string
	}{
		{"plain text", "hello", "hello"},
		{"link with a label", "see <https://example.com/a?b=1&amp;c=2|the notes>.", `see <a href="https://example.com/a?b=1&amp;c=2">the notes</a>.`},
		{"link without a label", "<https://example.com>", `<a href="https://example.com">https://example.com</a>`},
		{"email", "<mailto:ada@example.com|ada@example.com>", `<a href="mailto:ada@example.com">ada@example.com</a>`},
		{"unsafe link", "<javascript://example.com/%0aalert(1)|click>", "click"},
		{"known user", "<@U1>", `<a href="/team/U1">&lt;@ada&gt;</a>`},
		{"unknown user", "<@U2>", `<a href="/team/U2">&lt;@U2&gt;</a>`},
		{"known channel", "<#C1|old-name>", `<a href="/archives/C1">&lt;#general&gt;</a>`},
		{"unknown channel", "<#C2|random>", `<a href="/archives/C2">&lt;#random&gt;</a>`},
		{"broadcast", "<!here> hi", `<strong class="slack-rich-text-section-broadcast">@here</strong> hi`},
		{"user group", "<!subteam^S1|@devs>", "@devs"},
		{"date", "<!date^1737765162^{date_short}|Jan 25, 2025>", "Jan 25, 2025"},
		{"escaped by Slack", "Q&amp;A: 1 &lt; 2 &gt; 0", "Q&amp;A: 1 &lt; 2 &gt; 0"},
		{"unknown reference", `<b onclick="x">`, "&lt;b onclick=&#34;x&#34;&gt;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, s.renderRefs(tt.text))
		})
	}
}

func TestSlack_mbtSection(t *testing.T) {
	const link = "<https://example.com|Fix the login page>"
	const want = `<pre class="slack-section-text"><a href="https://example.com">Fix the login page</a></pre>`

	tests := []struct {
		name  string
		block *slack.SectionBlock
	}{
		{"text", slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, link, false, false), nil, nil)},
		{"fields", slack.NewSectionBlock(nil, []*slack.TextBlockObject{slack.NewTextBlockObject(slack.MarkdownType, link, false, false)}, nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := new(Slack).mbtSection(tt.block)
			assert.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}
