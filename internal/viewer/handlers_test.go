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
	"context"
	"errors"
	"io/fs"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rusq/slack"

	st "github.com/rusq/slackdump/v4/internal/structures"
	"github.com/rusq/slackdump/v4/internal/viewer/renderer"
	"github.com/rusq/slackdump/v4/source"
)

type canvasCommentsSourceStub struct {
	*aliasSourceStub
	roots   []slack.Message
	threads map[string][]slack.Message
}

func (s *canvasCommentsSourceStub) CanvasMessages(context.Context, string) (iter.Seq2[slack.Message, error], error) {
	return messageSeq(s.roots), nil
}

func (s *canvasCommentsSourceStub) CanvasThreadMessages(_ context.Context, _ string, threadTS string) (iter.Seq2[slack.Message, error], error) {
	return messageSeq(s.threads[threadTS]), nil
}

func newCanvasCommentsTestViewer(t *testing.T, roots []slack.Message, threads map[string][]slack.Message) *Viewer {
	t.Helper()
	base := newViewerRouteSource()
	base.wi = &slack.AuthTestResponse{}
	src := &canvasCommentsSourceStub{aliasSourceStub: base, roots: roots, threads: threads}
	v, err := New(t.Context(), "", src)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func Test_isInvalid(t *testing.T) {
	type args struct {
		path string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{"relative path", args{"../test.txt"}, true},
		{"home dir ref", args{"~/test.txt"}, true},
		{"filename with tilda #561", args{"test~1.txt"}, false},
		{"channel ID", args{"C01SPFM1KNY"}, false},
		{"channel and thread ID", args{"C01SPFM1KNY-1710000000.000001"}, false},
		{"decoded GHSA-chj8-j5fv-r3r5 payload", args{"CO69735E8A-../../../priv/CO69735E8A"}, true},
		{"backslash", args{`..\test.txt`}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isInvalid(tt.args.path); got != tt.want {
				t.Errorf("isInvalid() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_isInvalidFilename(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"plain", "hello.txt", false},
		{"double dot inside", "release..notes.txt", false},
		{"triple dot inside", "Q3...final.xlsx", false},
		{"leading tilde", "~draft.docx", false},
		{"tilde inside #561", "test~1.txt", false},
		{"hidden file", ".hidden", false},
		{"empty", "", true},
		{"dot", ".", true},
		{"dot dot", "..", true},
		{"parent traversal", "../x", true},
		{"slash", "a/b", true},
		{"backslash", `a\b`, true},
		{"nul", "x\x00", true},
		{"absolute", "/etc/passwd", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isInvalidFilename(tt.in); got != tt.want {
				t.Errorf("isInvalidFilename(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestStaticHandler_ServesEmbeddedAssets(t *testing.T) {
	src := newViewerRouteSource()
	src.wi = &slack.AuthTestResponse{}

	v, err := New(context.Background(), "", src)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	for _, tc := range []struct {
		path string
		want string
	}{
		{path: "/static/htmx.min.js", want: "var htmx="},
		{path: "/static/viewer.js", want: "function syncActiveChannel"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Host = "localhost"
			rr := httptest.NewRecorder()

			v.srv.Handler.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("static handler status = %d, want %d", rr.Code, http.StatusOK)
			}
			if rr.Body.Len() == 0 {
				t.Fatal("static handler returned empty body")
			}
			if !strings.Contains(rr.Body.String(), tc.want) {
				t.Fatalf("static handler should serve %s, got: %q", tc.path, rr.Body.String())
			}
		})
	}
}

func TestUserHandler_RendersFullPageWithoutHTMX(t *testing.T) {
	v := &Viewer{
		src: &aliasSourceStub{},
		um:  st.UserIndex{"U1": &slack.User{ID: "U1", Profile: slack.UserProfile{RealName: "Ada"}}},
		lg:  slog.Default(),
		r:   &renderer.Debug{},
		rts: renderer.NewRoutes(renderer.ModeLive),
	}
	initTemplates(v)

	req := httptest.NewRequest(http.MethodGet, "/team/U1", nil)
	req.SetPathValue("user_id", "U1")
	rr := httptest.NewRecorder()

	v.userHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("userHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("userHandler() response should include full page HTML: %q", body)
	}
	if !strings.Contains(body, "Profile") {
		t.Fatalf("userHandler() response should include profile panel: %q", body)
	}
}

func TestUserHandler_RendersHTMXUserPanel(t *testing.T) {
	v := &Viewer{
		src: &aliasSourceStub{},
		um: st.UserIndex{"U1": &slack.User{ID: "U1", Profile: slack.UserProfile{
			RealName: "Ada Lovelace",
			Image512: "https://example.com/avatar.png",
		}}},
		lg:  slog.Default(),
		r:   &renderer.Debug{},
		rts: renderer.NewRoutes(renderer.ModeLive),
	}
	initTemplates(v)

	req := httptest.NewRequest(http.MethodGet, "/team/U1", nil)
	req.Header.Set("HX-Request", "true")
	req.SetPathValue("user_id", "U1")
	rr := httptest.NewRecorder()

	v.userHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("userHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("userHandler() HTMX response should not include full page HTML: %q", body)
	}
	if !strings.Contains(body, "Ada Lovelace") {
		t.Fatalf("userHandler() HTMX response should include user details: %q", body)
	}
	if !strings.Contains(body, `<button type="button" id="close-user"`) || !strings.Contains(body, `aria-label="Close profile panel"`) {
		t.Fatalf("userHandler() HTMX response should include accessible close button: %q", body)
	}
	profileTitle := strings.Index(body, `<h3>Profile</h3>`)
	closeUser := strings.Index(body, `<button type="button" id="close-user"`)
	if profileTitle < 0 || closeUser < profileTitle {
		t.Fatalf("userHandler() HTMX response should render close button after profile title: %q", body)
	}
	if strings.Contains(body, "Unknown") {
		t.Fatalf("userHandler() HTMX response should not render unknown user: %q", body)
	}
}

func newHandlerTestViewer(src *aliasSourceStub) *Viewer {
	v := &Viewer{
		src: src,
		ch:  initChannels(src.chs),
		um:  st.NewUserIndex(src.users),
		lg:  slog.Default(),
		r:   &renderer.Debug{},
		rts: renderer.NewRoutes(renderer.ModeLive),
	}
	initTemplates(v)
	return v
}

func TestChannelHandler_RendersFullPageWithoutHTMX(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1", nil)
	rr := httptest.NewRecorder()

	v.channelHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("channelHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("channelHandler() should render full page HTML: %q", body)
	}
	if !strings.Contains(body, `hx-get="/archives/C1"`) {
		t.Fatalf("channelHandler() full page should preserve live HTMX routes: %q", body)
	}
	if !strings.Contains(body, "thread root") {
		t.Fatalf("channelHandler() should render channel messages: %q", body)
	}
}

func TestChannelHandler_RendersHTMXPartial(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1", nil)
	req.Header.Set("HX-Request", "true")
	rr := httptest.NewRecorder()

	v.channelHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("channelHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("channelHandler() HTMX response should not include full page HTML: %q", body)
	}
	if !strings.Contains(body, `id="tab-panel-conversation"`) {
		t.Fatalf("channelHandler() HTMX response should include conversation panel: %q", body)
	}
	if !strings.Contains(body, "thread root") {
		t.Fatalf("channelHandler() HTMX response should include message content: %q", body)
	}
}

func TestThreadHandler_RendersFullPageWithoutHTMX(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/1710000000.000001", nil)
	req.SetPathValue("ts", "1710000000.000001")
	rr := httptest.NewRecorder()

	v.threadHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("threadHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("threadHandler() should render full page HTML: %q", body)
	}
	if !strings.Contains(body, "Link to this thread") {
		t.Fatalf("threadHandler() should include thread panel: %q", body)
	}
	if !strings.Contains(body, `id="channel-link-C1"`) || !strings.Contains(body, `id="tab-panel-conversation"`) {
		t.Fatalf("threadHandler() full page should include sidebar and conversation content: %q", body)
	}
	if !strings.Contains(body, "thread root") || !strings.Contains(body, "reply body") {
		t.Fatalf("threadHandler() should render thread messages: %q", body)
	}
}

func TestThreadHandler_RendersHTMXPartial(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/1710000000.000001", nil)
	req.Header.Set("HX-Request", "true")
	req.SetPathValue("ts", "1710000000.000001")
	rr := httptest.NewRecorder()

	v.threadHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("threadHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("threadHandler() HTMX response should not include full page HTML: %q", body)
	}
	if !strings.Contains(body, "Link to this thread") {
		t.Fatalf("threadHandler() HTMX response should include thread body: %q", body)
	}
	if !strings.Contains(body, `<button type="button" id="close-thread"`) || !strings.Contains(body, `aria-label="Close thread panel"`) {
		t.Fatalf("threadHandler() HTMX response should include accessible close button: %q", body)
	}
	header := strings.Index(body, `<header class="thread-header">`)
	closeButton := strings.Index(body, `<button type="button" id="close-thread"`)
	title := strings.Index(body, `<h2>Thread: 1710000000.000001</h2>`)
	if header < 0 || title < header || closeButton < title {
		t.Fatalf("threadHandler() HTMX response should render close button after thread title: %q", body)
	}
}

func TestCanvasHandler_RendersFullPageWithoutHTMX(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas", nil)
	rr := httptest.NewRecorder()

	v.canvasHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("canvasHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("canvasHandler() should render full page HTML: %q", body)
	}
	if !strings.Contains(body, `src="/archives/C1/canvas/content"`) {
		t.Fatalf("canvasHandler() should include canvas iframe: %q", body)
	}
	if !strings.Contains(body, `id="channel-link-C1"`) || !strings.Contains(body, `id="tab-panel-canvas"`) {
		t.Fatalf("canvasHandler() full page should include sidebar and canvas content: %q", body)
	}
}

func TestCanvasHandler_RendersHTMXPartial(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas", nil)
	req.Header.Set("HX-Request", "true")
	rr := httptest.NewRecorder()

	v.canvasHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("canvasHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	body := rr.Body.String()
	if strings.Contains(body, "<!DOCTYPE html>") {
		t.Fatalf("canvasHandler() HTMX response should not include full page HTML: %q", body)
	}
	if !strings.Contains(body, `id="tab-panel-canvas"`) {
		t.Fatalf("canvasHandler() HTMX response should include canvas panel: %q", body)
	}
	if !strings.Contains(body, `sandbox="allow-same-origin"`) {
		t.Fatalf("canvasHandler() HTMX response should preserve iframe sandbox: %q", body)
	}
}

func TestCanvasCommentsHandler(t *testing.T) {
	root := slack.Message{Msg: slack.Msg{
		Timestamp:       "1720000000.000001",
		ThreadTimestamp: "1720000000.000001",
		ReplyCount:      1,
		User:            "U1",
		Text:            "context from the canvas",
	}}

	t.Run("HTMX list partial", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, []slack.Message{root}, nil)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments", nil)
		req.Host = "localhost"
		req.Header.Set("HX-Request", "true")
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
		}
		body := rr.Body.String()
		if strings.Contains(body, "<!DOCTYPE html>") {
			t.Fatalf("HTMX response should be a partial: %q", body)
		}
		for _, want := range []string{
			`id="canvas-comments-heading"`,
			"context from the canvas",
			"1 reply",
			`hx-target="#thread"`,
			`aria-label="Close canvas comments panel"`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("HTMX response missing %q: %q", want, body)
			}
		}
	})

	t.Run("direct list keeps canvas and sidebar", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, []slack.Message{root}, nil)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments", nil)
		req.Host = "localhost"
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		body := rr.Body.String()
		for _, want := range []string{
			"<!DOCTYPE html>",
			`class="container thread-open"`,
			`id="channel-link-C1"`,
			`id="tab-panel-canvas"`,
			`id="tab-btn-canvas"`,
			`aria-selected="true"`,
			`sandbox="allow-same-origin"`,
			"context from the canvas",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("direct response missing %q: %q", want, body)
			}
		}
	})

	t.Run("empty archive state", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, nil, nil)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments", nil)
		req.Host = "localhost"
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		if !strings.Contains(rr.Body.String(), "No canvas comments were archived.") {
			t.Fatalf("response should show empty state: %q", rr.Body.String())
		}
	})

	t.Run("unsupported source state", func(t *testing.T) {
		src := newViewerRouteSource()
		src.wi = &slack.AuthTestResponse{}
		v, err := New(t.Context(), "", src)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments", nil)
		req.Host = "localhost"
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		body := rr.Body.String()
		if !strings.Contains(body, "Canvas comments are unavailable for this archive format.") ||
			!strings.Contains(body, `disabled`) {
			t.Fatalf("response should show unavailable state and disabled control: %q", body)
		}
	})
}

func TestCanvasCommentHandler(t *testing.T) {
	const threadTS = "1720000000.000001"
	root := slack.Message{Msg: slack.Msg{
		Timestamp:       threadTS,
		ThreadTimestamp: threadTS,
		ReplyCount:      1,
		User:            "U1",
		Text:            "canvas discussion root",
	}}
	reply := slack.Message{Msg: slack.Msg{
		Timestamp:       "1720000001.000001",
		ThreadTimestamp: threadTS,
		User:            "U1",
		Text:            "canvas discussion reply",
	}}
	threads := map[string][]slack.Message{threadTS: {root, reply}}

	t.Run("HTMX detail partial", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, []slack.Message{root}, threads)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments/"+threadTS, nil)
		req.Host = "localhost"
		req.Header.Set("HX-Request", "true")
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		body := rr.Body.String()
		if strings.Contains(body, "<!DOCTYPE html>") ||
			!strings.Contains(body, "canvas discussion root") ||
			!strings.Contains(body, "canvas discussion reply") ||
			!strings.Contains(body, "Back to comments") {
			t.Fatalf("unexpected HTMX detail response: %q", body)
		}
	})

	t.Run("direct detail is deep-link safe", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, []slack.Message{root}, threads)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments/"+threadTS, nil)
		req.Host = "localhost"
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		body := rr.Body.String()
		for _, want := range []string{
			"<!DOCTYPE html>",
			`class="container thread-open"`,
			`id="tab-panel-canvas"`,
			`sandbox="allow-same-origin"`,
			"canvas discussion root",
			"canvas discussion reply",
			`href="/archives/C1/canvas/comments"`,
			`href="/archives/C1/canvas"`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("direct detail missing %q: %q", want, body)
			}
		}
	})

	t.Run("rejects invalid timestamp", func(t *testing.T) {
		v := newCanvasCommentsTestViewer(t, []slack.Message{root}, threads)
		req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/comments/~bad", nil)
		req.Host = "localhost"
		rr := httptest.NewRecorder()

		v.srv.Handler.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
		}
	})
}

func TestCanvasContentHandler_ServesCanvasHTML(t *testing.T) {
	v := newHandlerTestViewer(newViewerRouteSource())
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/content", nil)
	rr := httptest.NewRecorder()

	v.canvasContentHandler(rr, req, "C1")

	if rr.Code != http.StatusOK {
		t.Fatalf("canvasContentHandler() status = %d, want %d", rr.Code, http.StatusOK)
	}
	if got := rr.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("canvasContentHandler() content type = %q", got)
	}
	if !strings.Contains(rr.Body.String(), "canvas body") {
		t.Fatalf("canvasContentHandler() should stream canvas HTML: %q", rr.Body.String())
	}
}

func TestCanvasContentHandler_DegradesGracefullyWithoutFileByID(t *testing.T) {
	src := newViewerRouteSource()
	src.files = storageStub{
		fsys:      fstest.MapFS{},
		byName:    map[string]string{},
		byID:      map[string]string{},
		allowByID: false,
	}
	v := newHandlerTestViewer(src)
	req := httptest.NewRequest(http.MethodGet, "/archives/C1/canvas/content", nil)
	rr := httptest.NewRecorder()

	v.canvasContentHandler(rr, req, "C1")

	if rr.Code != http.StatusNotFound {
		t.Fatalf("canvasContentHandler() status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestViewer_fileHandler(t *testing.T) {
	tests := []struct {
		name       string
		id         string
		filename   string
		wantStatus int
		wantBody   string
	}{
		{"serves downloaded file", "F1", "hello.txt", http.StatusOK, "hello"},
		{"serves name with double dot", "F2", "release..notes.txt", http.StatusOK, "notes"},
		{"serves name with leading tilde", "F3", "~draft.docx", http.StatusOK, "draft"},
		{"rejects parent traversal in filename", "F1", "../hello.txt", http.StatusNotFound, ""},
		{"rejects dot-dot filename", "F1", "..", http.StatusNotFound, ""},
		{"rejects separator in filename", "F1", "x/hello.txt", http.StatusNotFound, ""},
		{"rejects traversal in id", "F1-..", "hello.txt", http.StatusNotFound, ""},
		{"missing file", "F1", "missing.txt", http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newHandlerTestViewer(newViewerRouteSource())
			req := httptest.NewRequest(http.MethodGet, "/slackdump/file/x/y", nil)
			req.SetPathValue("id", tt.id)
			req.SetPathValue("filename", tt.filename)
			rr := httptest.NewRecorder()

			v.fileHandler(rr, req)

			if rr.Code != tt.wantStatus {
				t.Fatalf("fileHandler() status = %d, want %d", rr.Code, tt.wantStatus)
			}
			if tt.wantStatus != http.StatusOK {
				return
			}
			if got := rr.Header().Get("Content-Type"); got != "application/octet-stream" {
				t.Errorf("fileHandler() content type = %q", got)
			}
			if rr.Body.String() != tt.wantBody {
				t.Errorf("fileHandler() body = %q, want %q", rr.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestViewer_RenderCanvasContent(t *testing.T) {
	t.Run("sanitized document includes CSP", func(t *testing.T) {
		v := newHandlerTestViewer(newViewerRouteSource())
		w := httptest.NewRecorder()

		if err := v.RenderCanvasContent(t.Context(), "C1", w); err != nil {
			t.Fatalf("RenderCanvasContent() error = %v", err)
		}
		body := w.Body.String()
		if !strings.HasPrefix(body, "<!DOCTYPE html>") {
			t.Fatalf("RenderCanvasContent() should return a complete document, got %q", body)
		}
		if !strings.Contains(body, `http-equiv="Content-Security-Policy"`) {
			t.Fatalf("RenderCanvasContent() should include a CSP meta tag, got %q", body)
		}
	})

	t.Run("missing canvas returns not exist", func(t *testing.T) {
		v := newHandlerTestViewer(&aliasSourceStub{
			chs: []slack.Channel{{
				GroupConversation: slack.GroupConversation{
					Name:         "general",
					Conversation: slack.Conversation{ID: "C1"},
				},
				IsChannel: true,
			}},
			files: source.NoStorage{},
		})

		err := v.RenderCanvasContent(t.Context(), "C1", httptest.NewRecorder())
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("RenderCanvasContent() error = %v, want fs.ErrNotExist", err)
		}
	})
}

func TestViewer_newFileHandler(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		wantCalled bool
		wantID     string
		wantCode   int
	}{
		{"valid channel", "/archives/C1", true, "C1", http.StatusOK},
		{"valid thread file id", "/archives/C1-1710000000.000001", true, "C1-1710000000.000001", http.StatusOK},
		{"encoded slash traversal", "/archives/C1-..%2F..%2F..%2Fpriv%2FC1", false, "", http.StatusNotFound},
		{"encoded dot-dot only", "/archives/..%2Fpriv", false, "", http.StatusNotFound},
		{"encoded backslash", "/archives/C1%5C..%5Cx", false, "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				called bool
				gotID  string
			)
			v := &Viewer{}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /archives/{id}", v.newFileHandler(func(w http.ResponseWriter, r *http.Request, id string) {
				called = true
				gotID = id
			}))
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rr := httptest.NewRecorder()

			mux.ServeHTTP(rr, req)

			if called != tt.wantCalled {
				t.Fatalf("inner handler called = %v, want %v", called, tt.wantCalled)
			}
			if gotID != tt.wantID {
				t.Errorf("id = %q, want %q", gotID, tt.wantID)
			}
			if rr.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rr.Code, tt.wantCode)
			}
		})
	}
}

func TestViewer_postRedirectHandler(t *testing.T) {
	tests := []struct {
		name         string
		ts           string
		query        string
		wantLocation string
	}{
		{
			name:         "channel message",
			ts:           "p1710063528879959",
			wantLocation: "/archives/C1#1710063528.879959",
		},
		{
			name:         "thread message",
			ts:           "p1738580940349469",
			query:        "?thread_ts=1737716342.919259",
			wantLocation: "/archives/C1/1737716342.919259#1738580940.349469",
		},
		{
			name:         "malicious thread_ts",
			ts:           "p1738580940349469",
			query:        "?thread_ts=//evil.com",
			wantLocation: "/archives/C1",
		},
		{
			name:         "invalid ts",
			ts:           "~x",
			wantLocation: "/archives/C1",
		},
		{
			name:         "short message id does not panic",
			ts:           "p123",
			wantLocation: "/archives/C1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newHandlerTestViewer(newViewerRouteSource())
			req := httptest.NewRequest(http.MethodGet, "/archives/C1/"+tt.ts+tt.query, nil)
			req.SetPathValue("ts", tt.ts)
			rr := httptest.NewRecorder()

			v.postRedirectHandler(rr, req, "C1")

			if rr.Code != http.StatusSeeOther {
				t.Fatalf("postRedirectHandler() status = %d, want %d", rr.Code, http.StatusSeeOther)
			}
			if got := rr.Header().Get("Location"); got != tt.wantLocation {
				t.Errorf("postRedirectHandler() Location = %q, want %q", got, tt.wantLocation)
			}
		})
	}
}
