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
	"reflect"
	"testing"

	"github.com/rusq/slack"

	st "github.com/rusq/slackdump/v4/internal/structures"
)

func TestViewer_reactions(t *testing.T) {
	v := &Viewer{
		um: st.NewUserIndex([]slack.User{
			{ID: "U1", Profile: slack.UserProfile{DisplayName: "Ada"}},
			{ID: "U2", Profile: slack.UserProfile{DisplayName: "Bob"}},
			{ID: "U3"},
		}),
	}
	tests := []struct {
		name      string
		reactions []slack.ItemReaction
		want      []reactionView
	}{
		{
			name: "no reactions",
			want: []reactionView{},
		},
		{
			name: "keeps the order",
			reactions: []slack.ItemReaction{
				{Name: "tada", Count: 2, Users: []string{"U1", "U2"}},
				{Name: "eyes", Count: 1, Users: []string{"U2"}},
			},
			want: []reactionView{
				{Emoji: "🎉", Count: 2, Title: "Ada, Bob reacted with :tada:"},
				{Emoji: "👀", Count: 1, Title: "Bob reacted with :eyes:"},
			},
		},
		{
			name:      "incomplete list of users",
			reactions: []slack.ItemReaction{{Name: "tada", Count: 5, Users: []string{"U1", "U2"}}},
			want:      []reactionView{{Emoji: "🎉", Count: 5, Title: "Ada, Bob and 3 more reacted with :tada:"}},
		},
		{
			name:      "user without a name",
			reactions: []slack.ItemReaction{{Name: "tada", Count: 2, Users: []string{"U3"}}},
			want:      []reactionView{{Emoji: "🎉", Count: 2, Title: "U3 and 1 more reacted with :tada:"}},
		},
		{
			name:      "no users",
			reactions: []slack.ItemReaction{{Name: "tada", Count: 5}},
			want:      []reactionView{{Emoji: "🎉", Count: 5, Title: "5 reacted with :tada:"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := slack.Message{Msg: slack.Msg{Reactions: tt.reactions}}
			if got := v.reactions(m); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Viewer.reactions() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func Test_reactionEmoji(t *testing.T) {
	tests := []struct {
		name string
		arg  string
		want string
	}{
		{"standard", "heart", "\u2764\ufe0f"},
		{"flag", "flag-nz", "\U0001f1f3\U0001f1ff"},
		{"slack satellite", "satellite", "\U0001f6f0\ufe0f"},
		{"slack umbrella", "umbrella", "\u2602\ufe0f"},
		{"slack snowman", "snowman", "\u2603\ufe0f"},
		{"not in the library", "melting_face", "\U0001fae0"},
		{"hyphenated", "man-shrugging", "\U0001f937\u200d\u2642\ufe0f"},
		{"hyphenated with skin tone", "woman-facepalming::skin-tone-3", "\U0001f926\U0001f3fc\u200d\u2640\ufe0f"},
		{"custom", "party_parrot", ":party_parrot:"},
		{"skin tone", "+1::skin-tone-2", "\U0001f44d\U0001f3fb"},
		{"skin tone replaces variation selector", "point_up::skin-tone-6", "\u261d\U0001f3ff"},
		{"skin tone in a joined sequence", "man_shrugging::skin-tone-4", "\U0001f937\U0001f3fd\u200d\u2642\ufe0f"},
		{"unknown skin tone", "+1::skin-tone-9", "\U0001f44d"},
		{"custom with skin tone", "party_parrot::skin-tone-2", ":party_parrot::skin-tone-2:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reactionEmoji(tt.arg); got != tt.want {
				t.Errorf("reactionEmoji() = %+q, want %+q", got, tt.want)
			}
		})
	}
}
