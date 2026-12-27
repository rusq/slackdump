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

package format

import (
	"bytes"
	"testing"

	"github.com/rusq/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rusq/slackdump/v4/types"
)

func TestCSV_Conversation(t *testing.T) {
	users := []slack.User{{ID: "U10H7D9RR", Name: "bob"}, {ID: "UP58RAHCJ", Name: "alice"}}

	broadcast := types.Message{Message: slack.Message{Msg: slack.Msg{
		Type:            "message",
		SubType:         "thread_broadcast",
		User:            "U10H7D9RR",
		Timestamp:       "1638554730.000000",
		ThreadTimestamp: "1638524854.042000",
		Text:            "reply 2",
	}}}
	withBroadcast := testMsg4t
	withBroadcast.ThreadReplies = []types.Message{testMsg4t.ThreadReplies[0], broadcast}

	tests := []struct {
		name  string
		m     []types.Message
		wantW string
	}{
		{
			"mentions and html escapes",
			[]types.Message{testMsg5},
			"1638497791.040300,general,bob,<@alice> 1 < 2 & 3\n",
		},
		{
			"thread replies follow the parent message",
			[]types.Message{testMsg4t, testMsg3},
			"1638524854.042000,general,alice,message 4\n" +
				"1638554726.042700,general,<external>:U01HPAR0YFN,\"blah blah, reply 1\"\n" +
				"1641541791.000000,general,bob,message 3\n",
		},
		{
			"reply that is also sent to the channel is written once",
			[]types.Message{withBroadcast, broadcast},
			"1638524854.042000,general,alice,message 4\n" +
				"1638554726.042700,general,<external>:U01HPAR0YFN,\"blah blah, reply 1\"\n" +
				"1638554730.000000,general,bob,reply 2\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := NewCSV().Conversation(t.Context(), &buf, users, &types.Conversation{Name: "general", Messages: tt.m})
			require.NoError(t, err)
			assert.Equal(t, tt.wantW, buf.String())
		})
	}
}
