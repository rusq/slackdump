package progress

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/rusq/slackdump/v4/stream"
)

// testReporter returns an active reporter without a render loop.
func testReporter() *Reporter {
	r := newReporter(io.Discard, false, func() int { return 80 })
	r.active = true
	return r
}

// seedPanel puts one channel in progress and one finished thread on r.
func seedPanel(r *Reporter) {
	r.Result(stream.Result{Type: stream.RTChannel, ChannelID: "C", ThreadCount: 1})
	r.Result(stream.Result{Type: stream.RTThread, ChannelID: "C", ThreadTS: "1", IsLast: true})
}

func TestReporter_Result(t *testing.T) {
	type counts struct {
		seen, done, expected, threadsDone int
	}
	ch := func(id string, threads int, last bool) stream.Result {
		return stream.Result{Type: stream.RTChannel, ChannelID: id, ThreadCount: threads, IsLast: last}
	}
	th := func(id, ts string, last bool) stream.Result {
		return stream.Result{Type: stream.RTThread, ChannelID: id, ThreadTS: ts, IsLast: last}
	}
	tests := []struct {
		name    string
		results []stream.Result
		want    counts
	}{
		{"no results", nil, counts{}},
		{"channel pages add up queued threads", []stream.Result{ch("C", 2, false), ch("C", 3, true)}, counts{1, 1, 5, 0}},
		{"channel in progress", []stream.Result{ch("C", 1, false)}, counts{1, 0, 1, 0}},
		{"thread done on its last page only", []stream.Result{ch("C", 1, true), th("C", "1", false), th("C", "1", true)}, counts{1, 1, 1, 1}},
		{"canvas discussion is one complete thread", []stream.Result{{Type: stream.RTCanvasThread, ChannelID: "F", ThreadTS: "1", IsLast: true}}, counts{0, 0, 1, 1}},
		{"direct thread without a channel page", []stream.Result{th("C", "1", true)}, counts{0, 0, 0, 1}},
		{"other result types are ignored", []stream.Result{{Type: stream.RTChannelInfo, ChannelID: "C"}, {Type: stream.RTSearch, Count: 5}}, counts{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newReporter(io.Discard, false, func() int { return 80 })
			for _, res := range tt.results {
				if err := r.Result(res); err != nil {
					t.Fatal(err)
				}
			}
			got := counts{len(r.channelsSeen), len(r.channelsDone), r.threadsExpected, r.threadsDone}
			if got != tt.want {
				t.Fatalf("counts = %+v, want %+v", got, tt.want)
			}
		})
	}
	t.Run("first result activates the panel", func(t *testing.T) {
		r := newReporter(io.Discard, false, func() int { return 80 })
		if r.isActive() {
			t.Fatal("new reporter is active")
		}
		r.Result(stream.Result{Type: stream.RTChannelInfo})
		if !r.isActive() {
			t.Fatal("result did not activate the panel")
		}
	})
	t.Run("concurrent with rendering", func(t *testing.T) {
		r := testReporter()
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := range 500 {
				r.Result(ch("C", 1, i == 499))
				r.Result(th("C", "1", true))
			}
		})
		wg.Go(func() {
			for range 500 {
				_ = r.lines(80)
			}
		})
		wg.Wait()
		if r.threadsDone != 500 || r.threadsExpected != 500 || len(r.channelsDone) != 1 {
			t.Fatalf("got %d/%d threads, %d channels", r.threadsDone, r.threadsExpected, len(r.channelsDone))
		}
	})
}

func Test_elapsed(t *testing.T) {
	if got := elapsed(26*time.Hour + 14*time.Minute + 32*time.Second); got != "26:14:32" {
		t.Fatal(got)
	}
}

func TestReporter_draw(t *testing.T) {
	t.Run("inactive, non-tty and tty panels", func(t *testing.T) {
		r := testReporter()
		var out bytes.Buffer
		r.output = &out
		r.tty = false
		r.active = false
		r.draw(false)
		if out.Len() != 0 {
			t.Fatalf("inactive reporter drew: %q", out.String())
		}
		r.active = true
		r.draw(false)
		if out.Len() != 0 {
			t.Fatalf("non-tty periodic snapshot: %q", out.String())
		}
		r.draw(true)
		if strings.Contains(out.String(), "\x1b") || strings.Count(out.String(), "\n") != 3 {
			t.Fatalf("non-tty final snapshot: %q", out.String())
		}
		out.Reset()
		r.tty = true
		r.width = func() int { return 35 }
		r.draw(false)
		r.draw(false)
		if !strings.Contains(out.String(), "\x1b[3A\r\x1b[J") {
			t.Fatalf("panel was not cleared: %q", out.String())
		}
		for _, line := range strings.Split(strings.ReplaceAll(out.String(), "\x1b[3A\r\x1b[J", ""), "\n") {
			if len(line) > 34 {
				t.Fatalf("line not truncated: %q", line)
			}
		}
	})
	t.Run("bars follow the terminal width", func(t *testing.T) {
		r := testReporter()
		r.tty = true
		seedPanel(r)
		width := 60
		r.width = func() int { return width }
		var out bytes.Buffer
		r.output = &out
		r.draw(true)
		small := strings.Split(out.String(), "\n")[0]
		out.Reset()
		width = 120
		r.draw(true)
		wide := strings.Split(out.String(), "\n")[0]
		size := func(s string) int {
			start, end := strings.Index(s, "["), strings.Index(s, "]")
			if start < 0 || end < start {
				t.Fatalf("missing bar: %q", s)
			}
			return end - start - 1
		}
		if size(small) < 1 || size(wide) <= size(small) {
			t.Fatalf("bars did not widen: small=%q wide=%q", small, wide)
		}
		for _, w := range []int{1, 8, 20, 30, 40, 60, 80, 120} {
			width = w
			out.Reset()
			r.draw(true)
			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(lines) != 3 {
				t.Fatalf("width %d: %q", w, out.String())
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > panelWidth(w, true) {
					t.Fatalf("width %d overflow: %q", w, line)
				}
			}
		}
	})
	t.Run("terminal reflow preserves prior logs", func(t *testing.T) {
		if os.Getenv("SLACKDUMP_RESIZE_CHILD") == "1" {
			resizeTerminalChild(t)
			return
		}
		resizeTerminalTest(t)
	})
}

func Test_bar(t *testing.T) {
	for _, tt := range []struct {
		done, total, width int
		want               string
	}{
		{0, 0, 0, "[]"}, {0, 0, 8, "[--------]"}, {3, 21, 14, "[##------------]"}, {6, 10, 10, "[######----]"}, {1, 3, -1, "[]"}, {5, 3, 4, "[####]"},
	} {
		if got := bar(tt.done, tt.total, tt.width); got != tt.want {
			t.Errorf("bar(%d,%d,%d)=%q want %q", tt.done, tt.total, tt.width, got, tt.want)
		}
	}
}

func TestReporter_lines(t *testing.T) {
	r := testReporter()
	r.Result(stream.Result{Type: stream.RTChannel, ChannelID: "C123", ThreadCount: 2})
	r.Result(stream.Result{Type: stream.RTChannel, ChannelID: "other", IsLast: true})
	r.Result(stream.Result{Type: stream.RTThread, ChannelID: "C123", ThreadTS: "1", IsLast: true})
	lines := r.lines(80)
	if !strings.Contains(lines[0], "1/2") || strings.Contains(lines[0], "discovering") || !strings.Contains(lines[1], "1/2 (discovering)") || strings.Contains(strings.Join(lines, ""), "C123") {
		t.Fatalf("unexpected panel: %v", lines)
	}
	r.Result(stream.Result{Type: stream.RTChannel, ChannelID: "C123", ThreadCount: 1, IsLast: true})
	lines = r.lines(80)
	if !strings.Contains(lines[0], "2/2") || !strings.Contains(lines[1], "1/3") || strings.Contains(lines[1], "discovering") {
		t.Fatalf("channels finished: %v", lines)
	}
	for _, ts := range []string{"2", "3", "4"} { // "4" is a direct thread link
		r.Result(stream.Result{Type: stream.RTThread, ChannelID: "C123", ThreadTS: ts, IsLast: true})
	}
	lines = r.lines(80)
	if lines[1] != "Threads   4 done" || !strings.HasPrefix(lines[2], "Runtime   ") {
		t.Fatalf("done past expected: %v", lines)
	}
}

func Test_panelWidth(t *testing.T) {
	for _, tt := range []struct {
		width int
		tty   bool
		want  int
	}{
		{80, true, 79}, {100, true, 80}, {30, true, 29}, {1, true, 0}, {0, true, 0}, {-5, true, 0}, {1, false, 80}, {120, false, 80},
	} {
		if got := panelWidth(tt.width, tt.tty); got != tt.want {
			t.Errorf("panelWidth(%d,%t)=%d want %d", tt.width, tt.tty, got, tt.want)
		}
	}
}

func TestFlags_Validate(t *testing.T) {
	for _, tt := range []struct {
		name    string
		flags   Flags
		wantErr bool
	}{
		{"enabled", Flags{Enabled: true, Interval: time.Second}, false},
		{"enabled zero interval", Flags{Enabled: true}, true},
		{"enabled negative interval", Flags{Enabled: true, Interval: -time.Second}, true},
		{"disabled zero interval", Flags{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.flags.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() = %v, wantErr %t", err, tt.wantErr)
			}
		})
	}
}

func TestFlagsFrom(t *testing.T) {
	t.Run("bound flags", func(t *testing.T) {
		var f Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		f.Bind(fs)
		if err := fs.Parse([]string{"-progress", "-progress-interval=2s"}); err != nil {
			t.Fatal(err)
		}
		got, err := FlagsFrom(fs)
		if err != nil || got != (Flags{Enabled: true, Interval: 2 * time.Second}) {
			t.Fatalf("FlagsFrom() = %+v, %v", got, err)
		}
	})
	t.Run("defaults", func(t *testing.T) {
		var f Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		f.Bind(fs)
		got, err := FlagsFrom(fs)
		if err != nil || got != (Flags{Interval: 5 * time.Second}) {
			t.Fatalf("FlagsFrom() = %+v, %v", got, err)
		}
	})
	t.Run("not bound", func(t *testing.T) {
		got, err := FlagsFrom(flag.NewFlagSet("test", flag.ContinueOnError))
		if err != nil || got != (Flags{}) {
			t.Fatalf("FlagsFrom() = %+v, %v", got, err)
		}
	})
	t.Run("interval missing", func(t *testing.T) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.Bool("progress", false, "")
		if _, err := FlagsFrom(fs); err == nil {
			t.Fatal("missing interval accepted")
		}
	})
}

func TestNew(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := New(f, 0); err == nil {
		t.Fatal("zero interval accepted")
	}
	r, err := New(f, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if r.tty {
		t.Fatal("regular file treated as a terminal")
	}
	time.Sleep(20 * time.Millisecond)
	r.Result(stream.Result{Type: stream.RTChannel, ChannelID: "C"})
	r.Stop()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Runtime") {
		t.Fatalf("no snapshot after activation: %q", data)
	}
	if strings.Index(string(data), "Channels") != 0 {
		t.Fatalf("drew before the first event: %q", data)
	}
}

func TestReporter_Stop(t *testing.T) {
	t.Run("inactive prints nothing", func(t *testing.T) {
		var out bytes.Buffer
		r := newReporter(&out, false, func() int { return 80 })
		r.Stop()
		if out.Len() != 0 {
			t.Fatalf("inactive reporter printed: %q", out.String())
		}
	})
	t.Run("active prints one final snapshot and is idempotent", func(t *testing.T) {
		var out bytes.Buffer
		r := testReporter()
		r.output = &out
		r.tty = true
		r.Stop()
		r.Stop()
		if strings.Count(out.String(), "Runtime") != 1 || strings.Contains(out.String(), "\x1b") {
			t.Fatalf("final snapshot: %q", out.String())
		}
		if r.drawn {
			t.Fatal("final snapshot left the panel marked as drawn")
		}
	})
}

func TestReporter_WithContext(t *testing.T) {
	r := testReporter()
	ctx := r.WithContext(context.Background())
	if !Enabled(ctx) || len(Options(ctx)) != 1 {
		t.Fatal("reporter not attached")
	}
	if Enabled(context.Background()) || Options(context.Background()) != nil {
		t.Fatal("reporter found in a bare context")
	}
}

func TestPanelWriter_Write(t *testing.T) {
	const clearSeq = "\x1b[3A\r\x1b[J"
	t.Run("passes through before the panel is drawn", func(t *testing.T) {
		var out bytes.Buffer
		r := newReporter(&out, true, func() int { return 80 })
		if _, err := io.WriteString(r.Writer(), "WARN message key=value\n"); err != nil {
			t.Fatal(err)
		}
		if out.String() != "WARN message key=value\n" {
			t.Fatalf("output %q", out.String())
		}
	})
	t.Run("clears and redraws the panel around a log line", func(t *testing.T) {
		var out bytes.Buffer
		r := testReporter()
		r.output = &out
		r.tty = true
		r.draw(false)
		if _, err := io.WriteString(r.Writer(), "WARN failed error=\"wrapped cause\"\n"); err != nil {
			t.Fatal(err)
		}
		text := out.String()
		i := strings.Index(text, clearSeq)
		j := strings.Index(text, "wrapped cause")
		if i < 0 || j < i || strings.Count(text, "Runtime") != 2 || strings.LastIndex(text, "Runtime") < j || !r.drawn {
			t.Fatalf("log/panel output %q", text)
		}
	})
	t.Run("partial line is not followed by the panel", func(t *testing.T) {
		var out bytes.Buffer
		r := testReporter()
		r.output = &out
		r.tty = true
		r.draw(false)
		w := r.Writer()
		io.WriteString(w, "partial")
		if strings.Count(out.String(), "Runtime") != 1 || r.drawn {
			t.Fatalf("panel drawn after a partial line: %q", out.String())
		}
		r.draw(false)
		if strings.Count(out.String(), "Runtime") != 1 {
			t.Fatalf("tick drew mid-line: %q", out.String())
		}
		io.WriteString(w, " line\n")
		r.draw(false)
		if !strings.Contains(out.String(), "partial line\n") || strings.Count(out.String(), "Runtime") != 2 {
			t.Fatalf("panel not resumed: %q", out.String())
		}
	})
	t.Run("non-tty output gets no periodic snapshots", func(t *testing.T) {
		var out bytes.Buffer
		r := testReporter()
		r.output = &out
		r.draw(false)
		io.WriteString(r.Writer(), "INFO hello\n")
		if out.String() != "INFO hello\n" {
			t.Fatalf("output %q", out.String())
		}
	})
	t.Run("long log lines are not truncated", func(t *testing.T) {
		var out bytes.Buffer
		r := testReporter()
		r.output = &out
		r.tty = true
		r.draw(false)
		message := strings.Repeat("x", 120)
		io.WriteString(r.Writer(), message+"\n")
		if !strings.Contains(out.String(), message) {
			t.Fatalf("log line truncated: %q", out.String())
		}
	})
	t.Run("concurrent writes", func(t *testing.T) {
		r := testReporter()
		r.tty = true
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 50 {
					io.WriteString(r.Writer(), "line\n")
					r.draw(false)
				}
			})
		}
		wg.Wait()
	})
}
