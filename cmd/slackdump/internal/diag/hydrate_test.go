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

package diag

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rusq/slack"
	gomock "go.uber.org/mock/gomock"

	"github.com/rusq/fsadapter/mocks/mock_fsadapter"

	"github.com/rusq/slackdump/v4/internal/network"
	"github.com/rusq/slackdump/v4/internal/testutil"
	"github.com/rusq/slackdump/v4/mocks/mock_downloader"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func init() {
	slog.SetLogLoggerLevel(slog.LevelDebug)
}

func Test_debugdl_GetFileContext(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	for _, tt := range []struct {
		name, url string
		wantErr   error
	}{
		{"non-Slack host", "https://example.org/file?t=secret", network.ErrUntrustedFileURL},
		{"HTTP", "http://files.slack.com/file?t=secret", network.ErrUntrustedFileURL},
		{"missing token", "https://files.slack.com/file", errNoToken},
		{"empty token", "https://files.slack.com/file?t=", errNoToken},
		{"valid file", "https://files.slack.com/private/report.pdf?t=secret", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()
			err := (debugdl{}).GetFileContext(t.Context(), tt.url, io.Discard)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				if logs.Len() != 0 {
					t.Errorf("unexpected preview for rejected URL: %s", logs.String())
				}
				return
			}
			got := logs.String()
			if !strings.Contains(got, "file=report.pdf") || strings.Contains(got, "secret") || strings.Contains(got, "private") {
				t.Errorf("expected filename-only preview, got %q", got)
			}
		})
	}
}

func Test_httpget_GetFileContext(t *testing.T) {
	const file = "https://files.slack.com/download?t=secret"
	for _, tt := range []struct {
		name, initial, redirect string
		calls                   int
		wantErr                 error
	}{
		{"invalid URL", "invalidURL", "", 0, network.ErrUntrustedFileURL},
		{"non-Slack host", "https://example.org/file?t=secret", "", 0, network.ErrUntrustedFileURL},
		{"HTTP", "http://files.slack.com/file?t=secret", "", 0, network.ErrUntrustedFileURL},
		{"missing token", "https://files.slack.com/download", "", 0, errNoToken},
		{"Slack", file, "", 1, nil},
		{"GovSlack", "https://files.slack-gov.com/download?t=secret", "", 1, nil},
		{"workspace redirect", file, "https://team.slack.com/file", 2, nil},
		{"untrusted redirect", file, "https://example.org/file?t=secret", 1, network.ErrUntrustedFileURL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			h := httpget{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.String() != tt.initial && r.URL.String() != tt.redirect {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL)
				}
				resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("body"))}
				if calls == 1 && tt.redirect != "" {
					resp.StatusCode = http.StatusFound
					resp.Header = http.Header{"Location": {tt.redirect}}
				}
				return resp, nil
			})}
			var w bytes.Buffer
			err := h.GetFileContext(t.Context(), tt.initial, &w)
			if !errors.Is(err, tt.wantErr) || calls != tt.calls {
				t.Fatalf("got %v and %d requests, want %v and %d", err, calls, tt.wantErr, tt.calls)
			}
			want := "body"
			if err != nil {
				want = ""
			}
			if w.String() != want {
				t.Errorf("got %q, want %q", w.String(), want)
			}
		})
	}
	t.Run("redirect limit", func(t *testing.T) {
		calls := 0
		h := httpget{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 10 {
				t.Fatal("redirect limit exceeded")
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {file}}, Body: http.NoBody}, nil
		})}
		err := h.GetFileContext(t.Context(), file, io.Discard)
		if err == nil || calls != 10 || strings.Contains(err.Error(), "secret") {
			t.Fatalf("got %v after %d requests", err, calls)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		h := httpget{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			cancel()
			if r.Context().Err() == nil {
				t.Fatal("request not cancelled")
			}
			return nil, r.Context().Err()
		})}
		if err := h.GetFileContext(ctx, file, io.Discard); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
	t.Run("HTTP error", func(t *testing.T) {
		h := httpget{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 500, Status: "500 Internal Server Error", Body: io.NopCloser(strings.NewReader("error"))}, nil
		})}
		var w bytes.Buffer
		if err := h.GetFileContext(t.Context(), file, &w); err == nil || w.Len() != 0 {
			t.Fatalf("got %v, body %q", err, w.String())
		}
	})
}

var (
	TestFile1 = slack.File{ID: "1", Name: "file1", URLPrivateDownload: "testURL1"}
	TestFile2 = slack.File{ID: "2", Name: "file2", URLPrivateDownload: "testURL2"}
	TestFile3 = slack.File{ID: "3", Name: "file3", URLPrivateDownload: "testURL3"}
	TestFile4 = slack.File{ID: "4", Name: "file4", URLPrivateDownload: "testURL4"}

	TestMsgWFile1 = slack.Message{
		Msg: slack.Msg{
			Timestamp: "1",
			Files:     []slack.File{TestFile1, TestFile2},
		},
	}
	TestThreadStartWFile = slack.Message{
		Msg: slack.Msg{
			Timestamp:       "2",
			ThreadTimestamp: "2",
			Files:           []slack.File{TestFile3},
		},
	}
	TestThreadMsgWFile = slack.Message{
		Msg: slack.Msg{
			ThreadTimestamp: "2",
			Files:           []slack.File{TestFile4},
		},
	}

	TestChannels = []slack.Channel{
		{GroupConversation: slack.GroupConversation{
			Conversation: slack.Conversation{ID: "C01"},
			Name:         "channel1",
		}},
	}
	TestMessages       = []slack.Message{TestMsgWFile1, TestThreadStartWFile}
	TestThreadMessages = []slack.Message{TestThreadMsgWFile}
)

type fakewritecloser struct{}

func (f *fakewritecloser) Write(p []byte) (n int, err error) {
	return 0, nil
}

func (f *fakewritecloser) Close() error {
	return nil
}

func Test_downloadFiles(t *testing.T) {
	tests := []struct {
		name     string
		expectFn func(m *Mocksourcer, fs *mock_fsadapter.MockFSCloser, d *mock_downloader.MockGetFiler)
		wantErr  bool
	}{
		{
			"single message w 2 files",
			func(m *Mocksourcer, fs *mock_fsadapter.MockFSCloser, d *mock_downloader.MockGetFiler) {
				m.EXPECT().Channels(gomock.Any()).Return(TestChannels, nil)
				m.EXPECT().AllMessages(gomock.Any(), "C01").Return(testutil.Slice2Seq2([]slack.Message{TestMsgWFile1}), nil)

				fs.EXPECT().Create(filepath.Join("__uploads", "1", "file1")).Return(&fakewritecloser{}, nil)
				fs.EXPECT().Create(filepath.Join("__uploads", "2", "file2")).Return(&fakewritecloser{}, nil)

				d.EXPECT().GetFileContext(gomock.Any(), "testURL1", gomock.Any()).Return(nil)
				d.EXPECT().GetFileContext(gomock.Any(), "testURL2", gomock.Any()).Return(nil)
			},
			false,
		},
		{
			"all ok",
			func(m *Mocksourcer, fs *mock_fsadapter.MockFSCloser, d *mock_downloader.MockGetFiler) {
				m.EXPECT().Channels(gomock.Any()).Return(TestChannels, nil)
				m.EXPECT().AllMessages(gomock.Any(), "C01").Return(testutil.Slice2Seq2(TestMessages), nil)
				m.EXPECT().AllThreadMessages(gomock.Any(), "C01", "2").Return(testutil.Slice2Seq2(TestThreadMessages), nil)

				fs.EXPECT().Create(filepath.Join("__uploads", "1", "file1")).Return(&fakewritecloser{}, nil)
				fs.EXPECT().Create(filepath.Join("__uploads", "2", "file2")).Return(&fakewritecloser{}, nil)
				fs.EXPECT().Create(filepath.Join("__uploads", "3", "file3")).Return(&fakewritecloser{}, nil)
				fs.EXPECT().Create(filepath.Join("__uploads", "4", "file4")).Return(&fakewritecloser{}, nil)

				d.EXPECT().GetFileContext(gomock.Any(), "testURL1", gomock.Any()).Return(nil)
				d.EXPECT().GetFileContext(gomock.Any(), "testURL2", gomock.Any()).Return(nil)
				d.EXPECT().GetFileContext(gomock.Any(), "testURL3", gomock.Any()).Return(nil)
				d.EXPECT().GetFileContext(gomock.Any(), "testURL4", gomock.Any()).Return(nil)
			},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := NewMocksourcer(ctrl)
			fs := mock_fsadapter.NewMockFSCloser(ctrl)
			d := mock_downloader.NewMockGetFiler(ctrl)
			if tt.expectFn != nil {
				tt.expectFn(ms, fs, d)
			}
			if err := downloadFiles(t.Context(), d, fs, ms); (err != nil) != tt.wantErr {
				t.Errorf("downloadFiles() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
