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

package chunk

import (
	"reflect"
	"testing"

	"github.com/rusq/slackdump/v4/internal/structures"
)

func TestToFileID(t *testing.T) {
	type args struct {
		channelID     string
		threadTS      string
		includeThread bool
	}
	tests := []struct {
		name string
		args args
		want FileID
	}{
		{
			"just a channel",
			args{
				channelID:     "C12345678",
				threadTS:      "",
				includeThread: false,
			},
			"C12345678",
		},
		{
			"channel and thread",
			args{
				channelID:     "C12345678",
				threadTS:      "12345678.123456",
				includeThread: true,
			},
			"C12345678-12345678.123456",
		},
		{
			"channel and empty thread",
			args{
				channelID:     "C12345678",
				threadTS:      "",
				includeThread: true,
			},
			"C12345678",
		},
		{
			"channel and thread, but includeThread is false",
			args{
				channelID:     "C12345678",
				threadTS:      "12345678.123456",
				includeThread: false,
			},
			"C12345678",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ToFileID(tt.args.channelID, tt.args.threadTS, tt.args.includeThread); got != tt.want {
				t.Errorf("ToFileID() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLinkToFileID(t *testing.T) {
	type args struct {
		sl            structures.SlackLink
		includeThread bool
	}
	tests := []struct {
		name string
		args args
		want FileID
	}{
		{
			"just a channel",
			args{
				sl:            structures.SlackLink{Channel: "C12345678"},
				includeThread: false,
			},
			"C12345678",
		},
		{
			"channel and thread",
			args{
				sl:            structures.SlackLink{Channel: "C12345678", ThreadTS: "12345678.123456"},
				includeThread: true,
			},
			"C12345678-12345678.123456",
		},
		{
			"channel and empty thread",
			args{
				sl:            structures.SlackLink{Channel: "C12345678"},
				includeThread: true,
			},
			"C12345678",
		},
		{
			"channel and thread, but includeThread is false",
			args{
				sl:            structures.SlackLink{Channel: "C12345678", ThreadTS: "12345678.123456"},
				includeThread: false,
			},
			"C12345678",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LinkToFileID(tt.args.sl, tt.args.includeThread); got != tt.want {
				t.Errorf("LinkToFileID() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFileID_Split(t *testing.T) {
	tests := []struct {
		name          string
		id            FileID
		wantChannelID string
		wantThreadTS  string
	}{
		{
			"just a channel",
			"C12345678",
			"C12345678",
			"",
		},
		{
			"channel and thread",
			"C12345678-12345678.123456",
			"C12345678",
			"12345678.123456",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotChannelID, gotThreadTS := tt.id.Split()
			if gotChannelID != tt.wantChannelID {
				t.Errorf("FileID.Split() gotChannelID = %v, want %v", gotChannelID, tt.wantChannelID)
			}
			if gotThreadTS != tt.wantThreadTS {
				t.Errorf("FileID.Split() gotThreadTS = %v, want %v", gotThreadTS, tt.wantThreadTS)
			}
		})
	}
}

func TestFileID_SlackLink(t *testing.T) {
	tests := []struct {
		name string
		id   FileID
		want structures.SlackLink
	}{
		{
			"just a channel",
			"C12345678",
			structures.SlackLink{Channel: "C12345678"},
		},
		{
			"channel and thread",
			"C12345678-12345678.123456",
			structures.SlackLink{Channel: "C12345678", ThreadTS: "12345678.123456"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.id.SlackLink(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FileID.SlackLink() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFileID_String(t *testing.T) {
	tests := []struct {
		name string
		id   FileID
		want string
	}{
		{
			"just a channel",
			"C12345678",
			"C12345678",
		},
		{
			"channel and thread",
			"C12345678-12345678.123456",
			"C12345678-12345678.123456",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.id.String(); got != tt.want {
				t.Errorf("FileID.String() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFileID_Valid(t *testing.T) {
	tests := []struct {
		name string
		id   FileID
		want bool
	}{
		{"channel", "C12345678", true},
		{"channel and thread", "C12345678-12345678.123456", true},
		{"well-known file", FUsers, true},
		{"empty", "", false},
		{"dot-dot", "..", false},
		{"dot-dot prefix", "../C1", false},
		{"nested dot-dot", "a/../b", false},
		{"advisory payload", "CO69735E8A-../../../priv/CO69735E8A", false},
		{"backslash traversal", `..\x`, false},
		{"backslash separator", `a\b`, false},
		{"slash separator", "a/b", false},
		{"absolute path", "/etc/passwd", false},
		{"NUL byte", "C1\x00", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.id.Valid(); got != tt.want {
				t.Errorf("FileID(%q).Valid() = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}
