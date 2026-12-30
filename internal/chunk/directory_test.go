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
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rusq/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rusq/slackdump/v4/internal/fixtures"
	"github.com/rusq/slackdump/v4/internal/testutil"
)

// assortment of channel info chunks
var (
	TestPublicChannelInfo = Chunk{
		ChannelID: "C01SPFM1KNY",
		Type:      CChannelInfo,
		Channel: &slack.Channel{
			GroupConversation: slack.GroupConversation{
				Conversation: slack.Conversation{
					ID:       "C01SPFM1KNY",
					IsShared: false,
				},
				Name:       "test",
				IsArchived: false,
			},
			IsChannel: true,
			IsMember:  true,
			IsGeneral: false,
		},
	}
	TestDMChannelInfo = Chunk{
		ChannelID: "D01MN4X7UGP",
		Type:      CChannelInfo,
		Channel: &slack.Channel{
			GroupConversation: slack.GroupConversation{
				Conversation: slack.Conversation{
					ID:          "D01MN4X7UGP",
					IsOpen:      true,
					IsIM:        true,
					IsPrivate:   true,
					IsOrgShared: false,
				},
			},
		},
	}
	TestChannelUsers = Chunk{
		ChannelID: "C01SPFM1KNY",
		Type:      CChannelUsers,
		ChannelUsers: []string{
			"U01SPFM1KNY",
			"U01SPFM1KNZ",
			"U01SPFM1KNA",
		},
	}
)

// assortment of message chunks
var (
	TestPublicChannelMessages = Chunk{
		Type:      CMessages,
		ChannelID: "C01SPFM1KNY",
		Messages: []slack.Message{
			fixtures.Load[slack.Message](fixtures.TestMessage),
		},
	}
)

func TestDirectory_Walk(t *testing.T) {
	fixtures.SkipOnWindows(t) // TODO: fix this test on Windows
	testChannels := fixtures.Load[[]slack.Channel](fixtures.TestChannelsJSON)
	channelInfos := make([]Chunk, len(testChannels))
	for _, ch := range testChannels {
		channelInfos = append(channelInfos, Chunk{
			Type:      CChannelInfo,
			ChannelID: ch.ID,
			Channel:   &ch,
		})
	}
	if len(channelInfos) == 0 {
		t.Fatal("fixture has no channels")
	}

	tests := []struct {
		name    string
		fsys    fs.FS
		want    []string
		wantErr bool
	}{
		{
			name: "invalid json in root",
			fsys: fstest.MapFS{
				"C123VALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[0])),
				},
				"C123INVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, []byte("invalid json")),
				},
				"C123VALID2.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[1])),
				},
			},
			want: []string{
				"C123VALID.json.gz",
				"C123VALID2.json.gz",
			},
		},
		{
			name: "should scan only top level dir",
			fsys: fstest.MapFS{
				"__uploads/CINVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, []byte("NaN")),
				},
				"__uploads/CVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[1])),
				},
				"__avatars/CVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[2])),
				},
				"somedir/CVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[3])),
				},
				"CVALID.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[0])),
				},
				"CANOTHER.json.gz": &fstest.MapFile{
					Data: testutil.GZCompress(t, testutil.MarshalJSON(t, channelInfos[1])),
				},
			},
			want: []string{
				"CVALID.json.gz",
				"CANOTHER.json.gz",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := testutil.PrepareTestDirectory(t, tt.fsys)
			d, err := OpenDir(dir)
			if err != nil {
				t.Fatalf("OpenDir() error = %v", err)
			}
			defer d.Close()
			var seen []string
			if err := d.Walk(func(name string, f *File, err error) error {
				if err != nil {
					return err
				}
				if f == nil {
					return errors.New("file is nil")
				}
				t.Logf("name: %q, trimmed: %q", name, strings.TrimLeft(name, dir))
				seen = append(seen, strings.TrimLeft(name, dir))
				return nil
			}); (err != nil) != tt.wantErr {
				t.Fatalf("Walk() wantErr: %v, got error = %v", tt.wantErr, err)
			}
			assert.ElementsMatch(t, tt.want, seen)
		})
	}
}

func TestDirectory_CanvasMessages(t *testing.T) {
	root := slack.Message{Msg: slack.Msg{
		Timestamp:       "1700000000.000001",
		ThreadTimestamp: "1700000000.000001",
		ReplyCount:      1,
		Text:            "root",
	}}
	reply := slack.Message{Msg: slack.Msg{
		Timestamp:       "1700000001.000001",
		ThreadTimestamp: root.Timestamp,
		Text:            "reply",
	}}
	rootWithoutReplies := slack.Message{Msg: slack.Msg{
		Timestamp:       "1700000002.000001",
		ThreadTimestamp: "1700000002.000001",
		Text:            "root without replies",
	}}
	data := append(
		testutil.MarshalJSON(t, Chunk{
			Type:      CCanvasMessages,
			ChannelID: "CCANVAS",
			Messages:  []slack.Message{root, rootWithoutReplies},
		}),
		testutil.MarshalJSON(t, Chunk{
			Type:      CCanvasThreadMessages,
			ChannelID: "CCANVAS",
			ThreadTS:  root.Timestamp,
			Parent:    &root,
			Messages:  []slack.Message{root, reply},
		})...,
	)
	dir := testutil.PrepareTestDirectory(t, fstest.MapFS{
		"CCANVAS.json.gz": &fstest.MapFile{Data: testutil.GZCompress(t, data)},
	})
	d, err := OpenDir(dir)
	require.NoError(t, err)
	defer d.Close()

	roots, err := d.CanvasMessages(t.Context(), "CCANVAS")
	require.NoError(t, err)
	require.Len(t, roots, 2)
	assert.Equal(t, "root", roots[0].Text)

	thread, err := d.CanvasThreadMessages(t.Context(), "CCANVAS", root.Timestamp)
	require.NoError(t, err)
	require.Len(t, thread, 2)
	assert.Equal(t, "reply", thread[1].Text)

	thread, err = d.CanvasThreadMessages(t.Context(), "CCANVAS", rootWithoutReplies.Timestamp)
	require.NoError(t, err)
	require.Len(t, thread, 1)
	assert.Equal(t, "root without replies", thread[0].Text)

	messages, err := d.AllMessages(t.Context(), "CCANVAS")
	require.NoError(t, err)
	assert.Empty(t, messages)
}

func TestDirectory_Open(t *testing.T) {
	// layout:
	//   root/archive/C1.json.gz  - legitimate chunk file
	//   root/priv/C1.json.gz     - file outside of the archive directory
	root := t.TempDir()
	archiveDir := filepath.Join(root, "archive")
	privDir := filepath.Join(root, "priv")
	for _, dir := range []string{archiveDir, privDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeChunk := func(t *testing.T, filename string) {
		t.Helper()
		f, err := os.Create(filename)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		gz := gzip.NewWriter(f)
		if err := json.NewEncoder(gz).Encode(TestPublicChannelInfo); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeChunk(t, filepath.Join(archiveDir, "C1"+ChunkExt))
	writeChunk(t, filepath.Join(privDir, "C1"+ChunkExt))

	tests := []struct {
		name    string
		id      FileID
		wantErr bool
	}{
		{"valid file", "C1", false},
		{"missing file", "C2", true},
		{"dot-dot traversal", "../priv/C1", true},
		{"advisory payload", "C1-../../../priv/C1", true},
		{"absolute path", FileID(filepath.Join(privDir, "C1")), true},
	}
	for _, cache := range []bool{true, false} {
		d, err := OpenDir(archiveDir, WithCache(cache))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/cache=%v", tt.name, cache), func(t *testing.T) {
				f, err := d.Open(tt.id)
				if tt.wantErr {
					require.Error(t, err)
					assert.ErrorIs(t, err, fs.ErrNotExist)
					return
				}
				require.NoError(t, err)
				f.Close()
			})
		}
	}
}
