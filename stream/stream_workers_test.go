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

package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rusq/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/rusq/slackdump/v4/internal/client"
	"github.com/rusq/slackdump/v4/internal/client/mock_client"
	"github.com/rusq/slackdump/v4/internal/edge"
	"github.com/rusq/slackdump/v4/internal/fixtures"
	"github.com/rusq/slackdump/v4/internal/network"
	"github.com/rusq/slackdump/v4/internal/structures"
	"github.com/rusq/slackdump/v4/mocks/mock_processor"
	"github.com/rusq/slackdump/v4/processor"
)

type canvasConversations struct {
	processor.Conversations
	processor.CanvasMessenger
}

type canvasSlack struct {
	client.Slack
	supported bool
	roots     []slack.Message
	err       error
	calls     int
}

func (c *canvasSlack) CanvasSupported() bool {
	return c.supported
}

func (c *canvasSlack) CanvasThreadRoots(context.Context, string) ([]slack.Message, error) {
	c.calls++
	return c.roots, c.err
}

func Test_canvasErrorReason(t *testing.T) {
	missingMetadata := newAPIError("canvas.threadRoots", fmt.Errorf("canvas editor/1: %w", edge.ErrCanvasMissingThreadMetadata))
	missingDocumentID := newAPIError("canvas.threadRoots", fmt.Errorf("%w for file %q", edge.ErrCanvasMissingDocumentID, "FCANVAS"))
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"wrapped missing metadata", missingMetadata, "missing thread metadata"},
		{"wrapped missing document ID", missingDocumentID, "missing document ID"},
		{"same metadata text", errors.New(missingMetadata.Error()), ""},
		{"same document ID text", errors.New(missingDocumentID.Error()), ""},
		{"files.info not visible", newAPIError("files.info", slack.SlackErrorResponse{Err: "not_visible"}), "not visible to this Slack user"},
		{"files.info access denied", newAPIError("files.info", slack.SlackErrorResponse{Err: "access_denied"}), "this Slack user has no access"},
		{"files.info deleted", newAPIError("files.info", slack.SlackErrorResponse{Err: "file_deleted"}), "canvas was deleted"},
		{"wrapped files.info value error", fmt.Errorf("canvas file: %w", newAPIError("files.info", fmt.Errorf("Slack: %w", slack.SlackErrorResponse{Err: "not_visible"}))), "not visible to this Slack user"},
		{"unknown API error", newAPIError("canvas.threadRoots", errors.New("unexpected response")), ""},
		{"not visible in other API", newAPIError("canvas.threadRoots", slack.SlackErrorResponse{Err: "not_visible"}), "not visible to this Slack user"},
		{"access denied in other API", newAPIError("conversations.replies", slack.SlackErrorResponse{Err: "access_denied"}), "this Slack user has no access"},
		{"deleted in other API", newAPIError("canvas.threadRoots", slack.SlackErrorResponse{Err: "file_deleted"}), "canvas was deleted"},
		{"edge not visible", newAPIError("canvas.threadRoots", &edge.APIError{Err: "not_visible", Endpoint: "quip.lookupThreadIds"}), "not visible to this Slack user"},
		{"edge access denied", newAPIError("canvas.threadRoots", &edge.APIError{Err: "access_denied"}), "this Slack user has no access"},
		{"edge deleted", newAPIError("canvas.threadRoots", &edge.APIError{Err: "file_deleted"}), "canvas was deleted"},
		{"wrapped edge retry failure", newAPIError("canvas.threadRoots", &network.ErrRetryFailed{Err: fmt.Errorf("lookup: %w", &edge.APIError{Err: "not_visible"})}), "not visible to this Slack user"},
		{"bare edge not visible", &edge.APIError{Err: "not_visible"}, ""},
		{"edge not visible text", newAPIError("canvas.threadRoots", errors.New("not_visible")), ""},
		{"edge unknown code", newAPIError("canvas.threadRoots", &edge.APIError{Err: "unexpected_error"}), ""},
		{"bare not visible", slack.SlackErrorResponse{Err: "not_visible"}, ""},
		{"bare access denied", slack.SlackErrorResponse{Err: "access_denied"}, ""},
		{"files.info not visible text", newAPIError("files.info", errors.New("not_visible")), ""},
		{"files.info access denied text", newAPIError("files.info", errors.New("access_denied")), ""},
		{"files.info deleted text", newAPIError("files.info", errors.New("file_deleted")), ""},
		{"files.info not found", newAPIError("files.info", slack.SlackErrorResponse{Err: "file_not_found"}), ""},
		{"files.info unknown code", newAPIError("files.info", slack.SlackErrorResponse{Err: "unexpected_error"}), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, canvasErrorReason(tt.err))
		})
	}
}

func Test_logCanvasAPIError(t *testing.T) {
	const message = "canvas file unavailable"
	known := newAPIError("files.info", slack.SlackErrorResponse{Err: "not_visible"})
	unknown := newAPIError("files.info", errors.New("unexpected response"))
	for _, tt := range []struct {
		name       string
		level      slog.Level
		err        error
		wantReason string
		wantErr    bool
	}{
		{"known reason at info", slog.LevelInfo, known, "not visible to this Slack user", false},
		{"known reason at debug", slog.LevelDebug, known, "not visible to this Slack user", true},
		{"unknown reason at info", slog.LevelInfo, unknown, "", true},
		{"unknown reason at debug", slog.LevelDebug, unknown, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			lg := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.level}))

			logCanvasAPIError(t.Context(), lg, message, "COWNER", "FCANVAS", "CCANVAS", "123.456", tt.err)

			var records []map[string]any
			decoder := json.NewDecoder(&output)
			for decoder.More() {
				var record map[string]any
				require.NoError(t, decoder.Decode(&record))
				records = append(records, record)
			}
			require.Len(t, records, 1)
			record := records[0]
			assert.Equal(t, "WARN", record["level"])
			assert.Equal(t, message, record["msg"])
			assert.Equal(t, "COWNER", record["owner_channel_id"])
			assert.Equal(t, "FCANVAS", record["canvas_file_id"])
			assert.Equal(t, "CCANVAS", record["canvas_channel_id"])
			assert.Equal(t, "123.456", record["thread_ts"])
			if tt.wantReason != "" {
				assert.Equal(t, tt.wantReason, record["reason"])
			} else {
				assert.NotContains(t, record, "reason")
			}
			if tt.wantErr {
				assert.Equal(t, tt.err.Error(), record["err"])
			} else {
				assert.NotContains(t, record, "err")
			}
		})
	}
}

func TestStream_channelWorker(t *testing.T) {
	ctrl := gomock.NewController(t)
	ms := mock_client.NewMockSlack(ctrl)
	mc := mock_processor.NewMockConversations(ctrl)
	owner := &slack.Channel{
		GroupConversation: slack.GroupConversation{
			Conversation: slack.Conversation{ID: "COWNER"},
		},
		Properties: &slack.Properties{
			Canvas: slack.Canvas{FileId: "FCANVAS"},
		},
	}
	ms.EXPECT().
		GetConversationInfoContext(gomock.Any(), gomock.Any()).
		Return(owner, nil)
	ms.EXPECT().
		GetUsersInConversationContext(gomock.Any(), gomock.Any()).
		Return(nil, "", nil)
	mc.EXPECT().ChannelInfo(gomock.Any(), owner, "").Return(nil)
	mc.EXPECT().ChannelUsers(gomock.Any(), "COWNER", "", []string(nil)).Return(nil)
	ms.EXPECT().
		GetFileInfoContext(gomock.Any(), "FCANVAS", 0, 1).
		Return(&slack.File{ID: "FCANVAS"}, nil, nil, nil)
	mc.EXPECT().
		Files(gomock.Any(), owner, slack.Message{}, []slack.File{{ID: "FCANVAS"}}).
		Return(nil)
	ms.EXPECT().
		GetConversationHistoryContext(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, params *slack.GetConversationHistoryParameters) (*slack.GetConversationHistoryResponse, error) {
			assert.Equal(t, "COWNER", params.ChannelID, "legacy processors must not trigger hidden canvas history")
			return &slack.GetConversationHistoryResponse{
				SlackResponse: slack.SlackResponse{Ok: true},
			}, nil
		})
	mc.EXPECT().Messages(gomock.Any(), "COWNER", 0, true, []slack.Message(nil)).Return(nil)

	cs := New(ms, network.NoLimits)
	reqC := make(chan channelRequest, 1)
	reqC <- channelRequest{sl: structures.SlackLink{Channel: "COWNER"}}
	close(reqC)
	threadC := make(chan ordinaryThreadRequest, 1)
	canvasC := make(chan canvasThreadRequest, 1)
	canvasResultsC := make(chan canvasThreadResult, 1)
	results := make(chan Result, 2)

	cs.channelWorker(t.Context(), mc, results, threadC, canvasC, canvasResultsC, reqC)

	assert.Empty(t, threadC)
	require.Len(t, results, 1)
	result := <-results
	assert.Equal(t, RTChannel, result.Type)
	assert.NoError(t, result.Err)

	for _, tt := range []struct {
		name  string
		err   error
		fatal bool
	}{
		{"discovery timeout", fmt.Errorf("request: %w", context.DeadlineExceeded), true},
		{"discovery cancellation", fmt.Errorf("request: %w", context.Canceled), true},
		{"nonfatal discovery failure", errors.New("canvas unavailable"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			cl := mock_client.NewMockSlack(ctrl)
			proc := mock_processor.NewMockConversations(ctrl)
			cm := mock_processor.NewMockCanvasMessenger(ctrl)
			cl.EXPECT().GetConversationInfoContext(gomock.Any(), gomock.Any()).Return(owner, nil)
			cl.EXPECT().GetUsersInConversationContext(gomock.Any(), gomock.Any()).Return(nil, "", nil)
			proc.EXPECT().ChannelInfo(gomock.Any(), owner, "").Return(nil)
			proc.EXPECT().ChannelUsers(gomock.Any(), owner.ID, "", []string(nil)).Return(nil)
			cl.EXPECT().GetFileInfoContext(gomock.Any(), "FCANVAS", 0, 1).Return(&slack.File{ID: "FCANVAS"}, nil, nil, nil)
			proc.EXPECT().Files(gomock.Any(), owner, slack.Message{}, []slack.File{{ID: "FCANVAS"}}).Return(nil)
			if !tt.fatal {
				cl.EXPECT().GetConversationHistoryContext(gomock.Any(), gomock.Any()).Return(&slack.GetConversationHistoryResponse{SlackResponse: slack.SlackResponse{Ok: true}}, nil)
				proc.EXPECT().Messages(gomock.Any(), owner.ID, 0, true, []slack.Message(nil)).Return(nil)
			}
			cs := New(&canvasSlack{Slack: cl, supported: true, err: tt.err}, network.NoLimits)
			reqs := make(chan channelRequest, 1)
			reqs <- channelRequest{sl: structures.SlackLink{Channel: owner.ID}}
			close(reqs)
			results := make(chan Result, 2)
			cs.channelWorker(t.Context(), &canvasConversations{proc, cm}, results, make(chan ordinaryThreadRequest), make(chan canvasThreadRequest), make(chan canvasThreadResult), reqs)
			require.NoError(t, t.Context().Err(), "outer context must remain active")
			require.Len(t, results, 1)
			result := <-results
			if tt.fatal {
				require.Equal(t, RTCanvasThread, result.Type)
				require.Equal(t, "CCANVAS", result.ChannelID)
				require.ErrorIs(t, result.Err, tt.err)
			} else {
				require.Equal(t, RTChannel, result.Type)
				require.NoError(t, result.Err)
			}
		})
	}
}

func TestStream_channelWorker_canvasBypassesOrdinaryThreadBacklog(t *testing.T) {
	ctrl := gomock.NewController(t)
	ms := mock_client.NewMockSlack(ctrl)
	mc := mock_processor.NewMockConversations(ctrl)
	cm := mock_processor.NewMockCanvasMessenger(ctrl)
	owner := &slack.Channel{
		GroupConversation: slack.GroupConversation{
			Conversation: slack.Conversation{ID: "COWNER"},
		},
		Properties: &slack.Properties{
			Canvas: slack.Canvas{FileId: "FCANVAS"},
		},
	}
	root := slack.Message{Msg: slack.Msg{
		SubType:         structures.SubTypeDocumentCommentRoot,
		Timestamp:       "1.0",
		ThreadTimestamp: "1.0",
		ReplyCount:      1,
	}}
	reply := slack.Message{Msg: slack.Msg{
		Timestamp:       "2.0",
		ThreadTimestamp: root.Timestamp,
	}}
	canvasDone := make(chan struct{})
	ordinaryStarted := make(chan struct{})
	releaseOrdinary := make(chan struct{})
	ordinaryRoot := slack.Message{Msg: slack.Msg{Channel: "COLD", Timestamp: "10.0", ThreadTimestamp: "10.0"}}

	ms.EXPECT().GetConversationInfoContext(gomock.Any(), gomock.Any()).Return(owner, nil)
	ms.EXPECT().GetUsersInConversationContext(gomock.Any(), gomock.Any()).Return(nil, "", nil)
	ms.EXPECT().GetFileInfoContext(gomock.Any(), "FCANVAS", 0, 1).Return(&slack.File{ID: "FCANVAS"}, nil, nil, nil)
	ms.EXPECT().
		GetConversationRepliesContext(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, params *slack.GetConversationRepliesParameters) ([]slack.Message, bool, string, error) {
			if params.ChannelID == "COLD" {
				close(ordinaryStarted)
				<-releaseOrdinary
				return []slack.Message{ordinaryRoot}, false, "", nil
			}
			assert.Equal(t, "CCANVAS", params.ChannelID)
			return []slack.Message{root, reply}, false, "", nil
		}).
		Times(2)
	ms.EXPECT().
		GetConversationHistoryContext(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ *slack.GetConversationHistoryParameters) (*slack.GetConversationHistoryResponse, error) {
			select {
			case <-canvasDone:
			default:
				t.Fatal("ordinary channel history started before canvas discussions completed")
			}
			return &slack.GetConversationHistoryResponse{SlackResponse: slack.SlackResponse{Ok: true}}, nil
		})

	mc.EXPECT().ChannelInfo(gomock.Any(), owner, "").Return(nil)
	mc.EXPECT().ChannelUsers(gomock.Any(), "COWNER", "", []string(nil)).Return(nil)
	mc.EXPECT().Files(gomock.Any(), owner, slack.Message{}, []slack.File{{ID: "FCANVAS"}}).Return(nil)
	mc.EXPECT().Messages(gomock.Any(), "COWNER", 0, true, []slack.Message(nil)).Return(nil)
	mc.EXPECT().ThreadMessages(gomock.Any(), "COLD", ordinaryRoot, false, true, []slack.Message{ordinaryRoot}).Return(nil)
	cm.EXPECT().CanvasMessages(gomock.Any(), "CCANVAS", 1, true, []slack.Message{root}).Return(nil)
	cm.EXPECT().
		CanvasThreadMessages(gomock.Any(), "CCANVAS", root, true, []slack.Message{root, reply}).
		DoAndReturn(func(context.Context, string, slack.Message, bool, []slack.Message) error {
			close(canvasDone)
			return nil
		})

	canvasClient := &canvasSlack{
		Slack:     ms,
		supported: true,
		roots:     []slack.Message{root},
	}
	cs := New(canvasClient, network.NoLimits)
	proc := &canvasConversations{Conversations: mc, CanvasMessenger: cm}
	threadC := make(chan ordinaryThreadRequest, 1)
	threadC <- ordinaryThreadRequest{fetch: threadFetchSpec{channelID: "COLD", threadTS: "10.0"}}
	canvasC := make(chan canvasThreadRequest, 1)
	canvasResultsC := make(chan canvasThreadResult, 1)
	threadWorkerDone := make(chan struct{})
	go func() {
		defer close(threadWorkerDone)
		cs.canvasThreadWorker(t.Context(), proc, canvasResultsC, canvasC)
	}()
	ordinaryWorkerDone := make(chan struct{})
	go func() {
		defer close(ordinaryWorkerDone)
		cs.threadWorker(t.Context(), proc, make(chan Result, 1), threadC)
	}()
	<-ordinaryStarted

	reqC := make(chan channelRequest, 1)
	reqC <- channelRequest{sl: structures.SlackLink{Channel: "COWNER"}}
	close(reqC)
	results := make(chan Result, 2)
	cs.channelWorker(t.Context(), proc, results, threadC, canvasC, canvasResultsC, reqC)
	close(canvasC)
	<-threadWorkerDone
	close(releaseOrdinary)
	close(threadC)
	<-ordinaryWorkerDone

	require.Len(t, results, 2)
	assert.Equal(t, RTCanvasThread, (<-results).Type)
	assert.NoError(t, (<-results).Err)
}

func Test_hasSlackErrorCode(t *testing.T) {
	var nilEdge *edge.APIError
	for _, tc := range []struct {
		name  string
		err   error
		codes []string
		want  bool
	}{
		{"nil error", nil, []string{"invalid_auth"}, false},
		{"no codes", slack.SlackErrorResponse{Err: "invalid_auth"}, nil, false},
		{"slack value", slack.SlackErrorResponse{Err: "invalid_auth"}, []string{"invalid_auth"}, true},
		{"edge pointer", &edge.APIError{Err: "invalid_auth"}, []string{"invalid_auth"}, true},
		{"second code matches", &edge.APIError{Err: "token_revoked"}, []string{"invalid_auth", "token_revoked"}, true},
		{"wrapped in retry failure", newAPIError("canvas.threadRoots", &network.ErrRetryFailed{Err: fmt.Errorf("x: %w", &edge.APIError{Err: "not_visible"})}), []string{"not_visible"}, true},
		{"different code", slack.SlackErrorResponse{Err: "not_visible"}, []string{"invalid_auth"}, false},
		{"text only", errors.New("invalid_auth"), []string{"invalid_auth"}, false},
		{"typed nil edge error", fmt.Errorf("x: %w", nilEdge), []string{"", "invalid_auth"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, hasSlackErrorCode(tc.err, tc.codes...)) })
	}
}

func Test_canvasErrorIsFatal(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"invalid auth value", newAPIError("files.info", slack.SlackErrorResponse{Err: "invalid_auth"}), true},
		{"invalid auth wrapped value and retry failure", newAPIError("conversations.replies", &network.ErrRetryFailed{Err: fmt.Errorf("wrapped: %w", slack.SlackErrorResponse{Err: "invalid_auth"})}), true},
		{"edge invalid auth", newAPIError("canvas.threadRoots", &edge.APIError{Err: "invalid_auth", Endpoint: "quip.lookupThreadIds"}), true},
		{"edge invalid auth retry failure", newAPIError("canvas.threadRoots", &network.ErrRetryFailed{Err: &edge.APIError{Err: "invalid_auth"}}), true},
		{"not authed value", newAPIError("files.info", slack.SlackErrorResponse{Err: "not_authed"}), true},
		{"not authed edge", newAPIError("canvas.threadRoots", &edge.APIError{Err: "not_authed"}), true},
		{"token revoked value", newAPIError("files.info", slack.SlackErrorResponse{Err: "token_revoked"}), true},
		{"token revoked edge", newAPIError("canvas.threadRoots", &edge.APIError{Err: "token_revoked"}), true},
		{"token expired value", newAPIError("conversations.replies", slack.SlackErrorResponse{Err: "token_expired"}), true},
		{"token expired edge", newAPIError("canvas.threadRoots", &edge.APIError{Err: "token_expired"}), true},
		{"account inactive value", newAPIError("files.info", slack.SlackErrorResponse{Err: "account_inactive"}), true},
		{"account inactive edge", newAPIError("canvas.threadRoots", &edge.APIError{Err: "account_inactive"}), true},
		{"invalid auth text only", newAPIError("canvas.threadRoots", errors.New("invalid_auth")), false},
		{"not visible", newAPIError("files.info", slack.SlackErrorResponse{Err: "not_visible"}), false},
		{"edge not visible", newAPIError("canvas.threadRoots", &edge.APIError{Err: "not_visible"}), false},
		{"access denied", newAPIError("files.info", slack.SlackErrorResponse{Err: "access_denied"}), false},
		{"missing metadata", newAPIError("files.info", errors.New("canvas file not found")), false},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, canvasErrorIsFatal(tc.err)) })
	}
}

func TestStream_canvasFile(t *testing.T) {
	testChannel := fixtures.Load[[]*slack.Channel](fixtures.TestChannelsJSON)[0]
	type args struct {
		ctx context.Context
		// proc    processor.Conversations
		channel *slack.Channel
		fileId  string
	}
	tests := []struct {
		name      string
		fields    *Stream
		args      args
		expectFn  func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations)
		wantErr   bool
		wantAPI   bool
		wantFatal bool
	}{
		{
			name:   "file ID is empty",
			fields: &Stream{},
			args: args{
				ctx:     t.Context(),
				channel: &slack.Channel{},
				fileId:  "",
			},
			wantErr: false,
		},
		{
			name:   "getfileinfocontext returns an error",
			fields: &Stream{},
			args: args{
				ctx:    t.Context(),
				fileId: "F123456",
			},
			expectFn: func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations) {
				ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(nil, nil, nil, errors.New("getfileinfocontext error"))
			},
			wantErr:   true,
			wantAPI:   true,
			wantFatal: false,
		},
		{
			name:   "file not found",
			fields: &Stream{},
			args: args{
				ctx:    t.Context(),
				fileId: "F123456",
			},
			expectFn: func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations) {
				ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(nil, nil, nil, nil)
			},
			wantErr:   true,
			wantAPI:   true,
			wantFatal: false,
		},
		{
			name:   "success",
			fields: &Stream{},
			args: args{
				ctx:     t.Context(),
				channel: testChannel,
				fileId:  "F123456",
			},
			expectFn: func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations) {
				ms.EXPECT().
					GetFileInfoContext(gomock.Any(), "F123456", 0, 1).
					Return(&slack.File{ID: "F123456"}, nil, nil, nil)
				mc.EXPECT().
					Files(gomock.Any(), testChannel, slack.Message{}, []slack.File{{ID: "F123456"}}).
					Return(nil)
			},
			wantErr: false,
		},
		{
			name:   "processor returns an error",
			fields: &Stream{},
			args: args{
				ctx:     t.Context(),
				channel: testChannel,
				fileId:  "F123456",
			},
			expectFn: func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations) {
				ms.EXPECT().
					GetFileInfoContext(gomock.Any(), "F123456", 0, 1).
					Return(&slack.File{ID: "F123456"}, nil, nil, nil)
				mc.EXPECT().
					Files(gomock.Any(), testChannel, slack.Message{}, []slack.File{{ID: "F123456"}}).
					Return(assert.AnError)
			},
			wantErr:   true,
			wantFatal: true,
		},
		{
			name:   "context cancellation is fatal",
			fields: &Stream{},
			args: args{
				ctx:    t.Context(),
				fileId: "F123456",
			},
			expectFn: func(ms *mock_client.MockSlack, mc *mock_processor.MockConversations) {
				ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(nil, nil, nil, context.Canceled)
			},
			wantErr:   true,
			wantAPI:   true,
			wantFatal: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := mock_client.NewMockSlack(ctrl)
			mc := mock_processor.NewMockConversations(ctrl)
			if tt.expectFn != nil {
				tt.expectFn(ms, mc)
			}
			cs := tt.fields
			cs.client = ms
			cs.limits = limits(network.NoLimits)
			err := cs.canvasFile(tt.args.ctx, mc, tt.args.channel, tt.args.fileId)
			if (err != nil) != tt.wantErr {
				t.Errorf("Stream.canvasFile() error = %v, wantErr %v", err, tt.wantErr)
			}
			assert.Equal(t, tt.wantAPI, isAPIError(err))
			if err != nil {
				assert.Equal(t, tt.wantFatal, canvasErrorIsFatal(err))
			}
		})
	}
	t.Run("transient invalid auth is retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := mock_client.NewMockSlack(ctrl)
			mc := mock_processor.NewMockConversations(ctrl)
			gomock.InOrder(
				ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(nil, nil, nil, slack.SlackErrorResponse{Err: "invalid_auth"}),
				ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(&slack.File{ID: "F123456"}, nil, nil, nil),
			)
			mc.EXPECT().Files(gomock.Any(), testChannel, slack.Message{}, []slack.File{{ID: "F123456"}}).Return(nil)
			cs := New(ms, network.NoLimits)
			assert.NoError(t, cs.canvasFile(context.Background(), mc, testChannel, "F123456"))
		})
	})
	t.Run("persistent invalid auth is fatal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := mock_client.NewMockSlack(ctrl)
			mc := mock_processor.NewMockConversations(ctrl)
			ms.EXPECT().GetFileInfoContext(gomock.Any(), "F123456", 0, 1).Return(nil, nil, nil, slack.SlackErrorResponse{Err: "invalid_auth"}).Times(3)
			cs := New(ms, network.NoLimits)
			err := cs.canvasFile(context.Background(), mc, testChannel, "F123456")
			assert.ErrorIs(t, err, &network.ErrRetryFailed{})
			assert.True(t, isAPIError(err))
			assert.True(t, canvasErrorIsFatal(err))
		})
	})
}

func TestStream_canvasDiscussions(t *testing.T) {
	ctrl := gomock.NewController(t)
	ms := mock_client.NewMockSlack(ctrl)
	mc := mock_processor.NewMockConversations(ctrl)
	cm := mock_processor.NewMockCanvasMessenger(ctrl)
	owner := &slack.Channel{GroupConversation: slack.GroupConversation{
		Conversation: slack.Conversation{ID: "COWNER"},
	}}
	oldest := time.Unix(100, 0)
	latest := time.Unix(200, 0)
	root := slack.Message{Msg: slack.Msg{
		SubType:    structures.SubTypeDocumentCommentRoot,
		Timestamp:  "150.000001",
		ReplyCount: 2,
		Files:      []slack.File{{ID: "FATTACH"}},
	}}
	before := slack.Message{Msg: slack.Msg{SubType: structures.SubTypeDocumentCommentRoot, Timestamp: "99.999999"}}
	after := slack.Message{Msg: slack.Msg{SubType: structures.SubTypeDocumentCommentRoot, Timestamp: "200.000001"}}
	canvasClient := &canvasSlack{
		Slack:     ms,
		supported: true,
		roots:     []slack.Message{before, root, after},
	}
	mc.EXPECT().
		Files(gomock.Any(), owner, gomock.Any(), []slack.File{{ID: "FATTACH"}}).
		DoAndReturn(func(_ context.Context, _ *slack.Channel, parent slack.Message, _ []slack.File) error {
			assert.Equal(t, "150.000001", parent.Timestamp)
			return nil
		})
	cm.EXPECT().
		CanvasMessages(gomock.Any(), "CCANVAS", 1, true, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ int, _ bool, messages []slack.Message) error {
			require.Len(t, messages, 1)
			assert.Equal(t, messages[0].Timestamp, messages[0].ThreadTimestamp)
			return nil
		})

	cs := New(canvasClient, network.NoLimits)
	threadC := make(chan canvasThreadRequest, 1)
	completed := make(chan canvasThreadResult, 1)
	results := make(chan Result, 1)
	captured := make(chan canvasThreadRequest, 1)
	go func() {
		req := <-threadC
		captured <- req
		completed <- canvasThreadResult{channelID: req.fetch.channelID, threadTS: req.fetch.threadTS}
	}()
	err := cs.canvasDiscussions(t.Context(), mc, cm, threadC, completed, results, channelRequest{
		oldest: oldest,
		latest: latest,
	}, owner, "FCANVAS")
	require.NoError(t, err)
	assert.Equal(t, 1, canvasClient.calls)
	req := <-captured
	assert.Equal(t, "CCANVAS", req.fetch.channelID)
	assert.Equal(t, "150.000001", req.fetch.threadTS)
	assert.Equal(t, oldest, req.fetch.oldest)
	assert.Equal(t, latest, req.fetch.latest)
	assert.Same(t, owner, req.owner)
	assert.Equal(t, "FCANVAS", req.fileID)
	result := <-results
	assert.Equal(t, RTCanvasThread, result.Type)
	assert.Equal(t, "CCANVAS", result.ChannelID)
	assert.Equal(t, "150.000001", result.ThreadTS)
	assert.True(t, result.IsLast)

	unsupported := New(&canvasSlack{Slack: ms}, network.NoLimits)
	err = unsupported.canvasDiscussions(t.Context(), mc, cm, threadC, completed, results, channelRequest{}, owner, "FCANVAS")
	require.ErrorIs(t, err, client.ErrOpNotSupported)

	t.Run("cancelled discovery does not block on results", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cs := New(&canvasSlack{Slack: ms, supported: true, err: context.Canceled}, network.NoLimits)
		err := cs.canvasDiscussions(ctx, mc, cm, make(chan canvasThreadRequest), make(chan canvasThreadResult), make(chan Result), channelRequest{}, owner, "FCANVAS")
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("edge thread roots error", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			code       string
			wantResult bool
		}{
			{"invalid auth is fatal and published", "invalid_auth", true},
			{"not visible is skipped", "not_visible", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctrl := gomock.NewController(t)
					canvasClient := &canvasSlack{
						Slack:     mock_client.NewMockSlack(ctrl),
						supported: true,
						err:       fmt.Errorf("canvas quip.lookupThreadIds: %w", &edge.APIError{Err: tc.code, Endpoint: "quip.lookupThreadIds"}),
					}
					cs := New(canvasClient, network.NoLimits)
					results := make(chan Result, 1)

					err := cs.canvasDiscussions(context.Background(), mock_processor.NewMockConversations(ctrl), mock_processor.NewMockCanvasMessenger(ctrl), make(chan canvasThreadRequest), make(chan canvasThreadResult), results, channelRequest{}, owner, "FCANVAS")

					require.Error(t, err)
					assert.Equal(t, tc.wantResult, canvasErrorIsFatal(err))
					if !tc.wantResult {
						assert.Empty(t, results)
						return
					}
					require.Len(t, results, 1)
					result := <-results
					assert.Equal(t, RTCanvasThread, result.Type)
					assert.Equal(t, "CCANVAS", result.ChannelID)
					assert.True(t, hasSlackErrorCode(result.Err, "invalid_auth"))
				})
			})
		}
	})

	t.Run("processor failure publishes result", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		mc := mock_processor.NewMockConversations(ctrl)
		cm := mock_processor.NewMockCanvasMessenger(ctrl)
		root := slack.Message{Msg: slack.Msg{
			SubType:         structures.SubTypeDocumentCommentRoot,
			Timestamp:       "150.000001",
			ThreadTimestamp: "150.000001",
		}}
		canvasClient := &canvasSlack{
			Slack:     mock_client.NewMockSlack(ctrl),
			supported: true,
			roots:     []slack.Message{root},
		}
		cm.EXPECT().CanvasMessages(gomock.Any(), "CCANVAS", 0, true, []slack.Message{root}).Return(assert.AnError)
		cs := New(canvasClient, network.NoLimits)
		results := make(chan Result, 1)

		err := cs.canvasDiscussions(t.Context(), mc, cm, make(chan canvasThreadRequest), make(chan canvasThreadResult), results, channelRequest{}, owner, "FCANVAS")

		require.ErrorIs(t, err, assert.AnError)
		require.Len(t, results, 1)
		result := <-results
		assert.Equal(t, RTCanvasThread, result.Type)
		assert.Equal(t, "CCANVAS", result.ChannelID)
		assert.ErrorIs(t, result.Err, assert.AnError)
	})
}

func TestStream_filterCanvasRoots(t *testing.T) {
	messages := []slack.Message{
		{Msg: slack.Msg{Timestamp: "100.000000"}},
		{Msg: slack.Msg{Timestamp: "150.000000"}},
		{Msg: slack.Msg{Timestamp: "200.000000"}},
	}
	req := channelRequest{oldest: time.Unix(100, 0), latest: time.Unix(200, 0)}

	inclusive := &Stream{inclusive: true}
	got, err := inclusive.filterCanvasRoots(messages, req)
	require.NoError(t, err)
	assert.Equal(t, messages, got)

	exclusive := &Stream{}
	got, err = exclusive.filterCanvasRoots(messages, req)
	require.NoError(t, err)
	assert.Equal(t, messages[1:2], got)

	resume := New(nil, network.NoLimits, OptInclusive(false), OptIncludeOlderCanvasRoots())
	got, err = resume.filterCanvasRoots(messages, req)
	require.NoError(t, err)
	assert.Equal(t, messages[:2], got, "resume includes roots before oldest but still excludes roots at an exclusive latest bound")

	_, err = inclusive.filterCanvasRoots([]slack.Message{{Msg: slack.Msg{Timestamp: "invalid"}}}, req)
	require.Error(t, err)
}

func TestStream_procCanvasMsg(t *testing.T) {
	ctrl := gomock.NewController(t)
	mc := mock_processor.NewMockConversations(ctrl)
	cm := mock_processor.NewMockCanvasMessenger(ctrl)
	owner := &slack.Channel{GroupConversation: slack.GroupConversation{
		Conversation: slack.Conversation{ID: "COWNER"},
	}}
	roots := []slack.Message{
		{Msg: slack.Msg{SubType: structures.SubTypeDocumentCommentRoot, Timestamp: "1.0", ReplyCount: 2}},
		{Msg: slack.Msg{SubType: structures.SubTypeDocumentCommentRoot, Timestamp: "2.0"}},
		{Msg: slack.Msg{SubType: structures.SubTypeDocumentCommentRoot, Timestamp: "3.0", ReplyCount: 3}},
		{Msg: slack.Msg{SubType: "message", Timestamp: "4.0", ReplyCount: 4}},
	}
	cm.EXPECT().
		CanvasMessages(gomock.Any(), "CHIDDEN", 1, true, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ int, _ bool, messages []slack.Message) error {
			require.Len(t, messages, 3)
			for _, message := range messages {
				assert.Equal(t, message.Timestamp, message.ThreadTimestamp)
			}
			return nil
		})

	cs := &Stream{
		skipCanvasThread: func(_ context.Context, channelID, threadTS string, replyCount int) bool {
			assert.Equal(t, "CHIDDEN", channelID)
			return threadTS == "3.0" && replyCount == 3
		},
	}
	threads, err := cs.procCanvasMsg(t.Context(), mc, cm, owner, "CHIDDEN", "FHIDDEN", time.Time{}, time.Time{}, true, roots)
	require.NoError(t, err)
	require.Len(t, threads, 1)
	assert.Equal(t, "1.0", threads[0].fetch.threadTS)
	assert.Equal(t, "CHIDDEN", threads[0].fetch.channelID)
}

func Test_procCanvasThreadMsg(t *testing.T) {
	ctrl := gomock.NewController(t)
	mc := mock_processor.NewMockConversations(ctrl)
	cm := mock_processor.NewMockCanvasMessenger(ctrl)
	owner := &slack.Channel{GroupConversation: slack.GroupConversation{
		Conversation: slack.Conversation{ID: "COWNER"},
	}}
	messages := []slack.Message{
		{Msg: slack.Msg{Timestamp: "1.0", Files: []slack.File{{ID: "FROOT"}}}},
		{Msg: slack.Msg{Timestamp: "2.0", Files: []slack.File{{ID: "FREPLY"}}}},
	}
	mc.EXPECT().
		Files(gomock.Any(), owner, messages[1], []slack.File{{ID: "FREPLY"}}).
		Return(nil)
	cm.EXPECT().
		CanvasThreadMessages(gomock.Any(), "CHIDDEN", gomock.Any(), true, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, parent slack.Message, _ bool, got []slack.Message) error {
			assert.Equal(t, "1.0", parent.ThreadTimestamp)
			assert.Equal(t, "1.0", got[0].ThreadTimestamp)
			return nil
		})

	require.NoError(t, procCanvasThreadMsg(t.Context(), mc, cm, owner, "CHIDDEN", true, messages))
}

func TestStream_canvasThreadWorker(t *testing.T) {
	owner := &slack.Channel{GroupConversation: slack.GroupConversation{
		Conversation: slack.Conversation{ID: "COWNER"},
	}}
	messages := []slack.Message{
		{Msg: slack.Msg{Timestamp: "1.0", ThreadTimestamp: "1.0"}},
		{Msg: slack.Msg{Timestamp: "2.0", ThreadTimestamp: "1.0"}},
	}

	tests := []struct {
		name         string
		apiErr       error
		processorErr error
		wantErr      error
	}{
		{
			name: "canvas success emits no ordinary result",
		},
		{
			name:   "canvas API failure is warning only",
			apiErr: assert.AnError,
		},
		{
			name:   "canvas thread not found is warning only",
			apiErr: slack.SlackErrorResponse{Err: "thread_not_found"},
		},
		{
			name:         "canvas processor failure is fatal",
			processorErr: assert.AnError,
			wantErr:      assert.AnError,
		},
		{
			name:    "canvas cancellation is fatal",
			apiErr:  context.Canceled,
			wantErr: context.Canceled,
		},
		{
			name:    "canvas deadline is fatal",
			apiErr:  context.DeadlineExceeded,
			wantErr: context.DeadlineExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := mock_client.NewMockSlack(ctrl)
			mc := mock_processor.NewMockConversations(ctrl)
			cm := mock_processor.NewMockCanvasMessenger(ctrl)
			if tt.apiErr != nil {
				ms.EXPECT().
					GetConversationRepliesContext(gomock.Any(), gomock.Any()).
					Return(nil, false, "", tt.apiErr).
					MinTimes(1)
				if !errors.Is(tt.apiErr, context.Canceled) && !errors.Is(tt.apiErr, context.DeadlineExceeded) {
					fallback := messages[0]
					cm.EXPECT().
						CanvasThreadMessages(gomock.Any(), "CHIDDEN", fallback, true, []slack.Message{fallback}).
						Return(nil)
				}
			} else {
				ms.EXPECT().
					GetConversationRepliesContext(gomock.Any(), gomock.Any()).
					Return(messages, false, "", nil)
				cm.EXPECT().
					CanvasThreadMessages(gomock.Any(), "CHIDDEN", messages[0], true, messages).
					Return(tt.processorErr)
			}

			cs := New(ms, network.NoLimits)
			reqC := make(chan canvasThreadRequest, 1)
			parent := messages[0]
			reqC <- canvasThreadRequest{
				fetch:  threadFetchSpec{channelID: "CHIDDEN", threadTS: "1.0"},
				root:   parent,
				owner:  owner,
				fileID: "FHIDDEN",
			}
			close(reqC)
			completed := make(chan canvasThreadResult, 1)
			cs.canvasThreadWorker(t.Context(), &canvasConversations{
				Conversations:   mc,
				CanvasMessenger: cm,
			}, completed, reqC)

			require.Len(t, completed, 1)
			result := <-completed
			assert.Equal(t, "CHIDDEN", result.channelID)
			assert.Equal(t, "1.0", result.threadTS)
			assert.ErrorIs(t, result.err, tt.wantErr)
		})
	}
	t.Run("persistent invalid auth is fatal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ms := mock_client.NewMockSlack(ctrl)
			mc := mock_processor.NewMockConversations(ctrl)
			cm := mock_processor.NewMockCanvasMessenger(ctrl)
			original := fmt.Errorf("request: %w", slack.SlackErrorResponse{Err: "invalid_auth"})
			ms.EXPECT().GetConversationRepliesContext(gomock.Any(), gomock.Any()).Return(nil, false, "", original).Times(3)
			cs := New(ms, network.NoLimits)
			reqC := make(chan canvasThreadRequest, 1)
			reqC <- canvasThreadRequest{fetch: threadFetchSpec{channelID: "CHIDDEN", threadTS: "1.0"}, root: messages[0], owner: owner, fileID: "FHIDDEN"}
			close(reqC)
			completed := make(chan canvasThreadResult, 1)
			cs.canvasThreadWorker(context.Background(), &canvasConversations{Conversations: mc, CanvasMessenger: cm}, completed, reqC)
			result := <-completed
			assert.ErrorIs(t, result.err, original)
			assert.ErrorIs(t, result.err, &network.ErrRetryFailed{})
		})
	})
}

func TestStream_processCanvasThread(t *testing.T) {
	ctrl := gomock.NewController(t)
	ms := mock_client.NewMockSlack(ctrl)
	mc := mock_processor.NewMockConversations(ctrl)
	cm := mock_processor.NewMockCanvasMessenger(ctrl)
	owner := &slack.Channel{GroupConversation: slack.GroupConversation{
		Conversation: slack.Conversation{ID: "COWNER"},
	}}
	root := slack.Message{Msg: slack.Msg{
		Timestamp:       "1.0",
		ThreadTimestamp: "1.0",
		ReplyCount:      2,
	}}
	firstReply := slack.Message{Msg: slack.Msg{
		Timestamp:       "2.0",
		ThreadTimestamp: root.Timestamp,
	}}

	first := ms.EXPECT().
		GetConversationRepliesContext(gomock.Any(), gomock.Any()).
		Return([]slack.Message{root, firstReply}, true, "next", nil)
	ms.EXPECT().
		GetConversationRepliesContext(gomock.Any(), gomock.Any()).
		Return(nil, false, "", assert.AnError).
		After(first).
		MinTimes(1)
	cm.EXPECT().
		CanvasThreadMessages(gomock.Any(), "CHIDDEN", root, false, []slack.Message{root, firstReply}).
		Return(nil)
	cm.EXPECT().
		CanvasThreadMessages(gomock.Any(), "CHIDDEN", root, true, []slack.Message{root}).
		Return(nil)

	cs := New(ms, network.NoLimits)
	req := canvasThreadRequest{
		fetch:  threadFetchSpec{channelID: "CHIDDEN", threadTS: root.Timestamp},
		root:   root,
		owner:  owner,
		fileID: "FHIDDEN",
	}
	require.NoError(t, cs.processCanvasThread(t.Context(), &canvasConversations{
		Conversations:   mc,
		CanvasMessenger: cm,
	}, req))
}
