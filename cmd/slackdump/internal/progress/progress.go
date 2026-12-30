// Package progress reports optional, run-scoped streaming progress.
//
// The reporter draws a small panel on the terminal and exposes a writer that
// log output should go through: each write clears the panel, prints the log
// line and redraws the panel below it.  The package does not touch the global
// loggers; wiring the writer into logging is the caller's job.
package progress

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/rusq/slackdump/v4/stream"
)

const (
	flagEnabled  = "progress"
	flagInterval = "progress-interval"
)

// Flags configures progress reporting for a command.
type Flags struct {
	Enabled  bool
	Interval time.Duration
}

// Bind registers the progress flags on fs.
func (f *Flags) Bind(fs *flag.FlagSet) {
	fs.BoolVar(&f.Enabled, flagEnabled, false, "show archive progress on stderr")
	fs.DurationVar(&f.Interval, flagInterval, 5*time.Second, "progress refresh interval (positive duration)")
}

// ErrInvalidInterval is returned when progress is enabled with a non-positive
// refresh interval.
var ErrInvalidInterval = errors.New("-progress-interval must be positive")

// Validate checks the flags.  The interval only matters when progress is
// enabled.
func (f Flags) Validate() error {
	if f.Enabled && f.Interval <= 0 {
		return ErrInvalidInterval
	}
	return nil
}

// FlagsFrom reads the progress flags from a parsed flag set.  It returns zero
// Flags if the command does not bind them.
func FlagsFrom(fs *flag.FlagSet) (Flags, error) {
	var f Flags
	enabled := fs.Lookup(flagEnabled)
	if enabled == nil {
		return f, nil
	}
	getter, ok := enabled.Value.(flag.Getter)
	if !ok {
		return f, fmt.Errorf("-%s flag is not a boolean", flagEnabled)
	}
	if f.Enabled, ok = getter.Get().(bool); !ok {
		return f, fmt.Errorf("-%s flag is not a boolean", flagEnabled)
	}
	interval := fs.Lookup(flagInterval)
	if interval == nil {
		return f, fmt.Errorf("-%s flag is not available", flagInterval)
	}
	getter, ok = interval.Value.(flag.Getter)
	if !ok {
		return f, fmt.Errorf("-%s flag is not a duration", flagInterval)
	}
	if f.Interval, ok = getter.Get().(time.Duration); !ok {
		return f, fmt.Errorf("-%s flag is not a duration", flagInterval)
	}
	return f, nil
}

type contextKey struct{}

// Options returns streaming hooks for the current run, if enabled.
func Options(ctx context.Context) []stream.Option {
	if r, ok := ctx.Value(contextKey{}).(*Reporter); ok {
		return []stream.Option{stream.OptResultFn(r.Result)}
	}
	return nil
}

// Enabled reports whether a progress reporter is attached to ctx.
func Enabled(ctx context.Context) bool {
	_, ok := ctx.Value(contextKey{}).(*Reporter)
	return ok
}

// Reporter owns the state and renderer for one run.
type Reporter struct {
	mu              sync.Mutex
	channelsSeen    map[string]struct{} // channels with at least one result
	channelsDone    map[string]struct{} // channels whose last page arrived
	threadsExpected int                 // threads queued from channel pages
	threadsDone     int
	active          bool // set by the first result; the panel is hidden until then
	start           time.Time

	output io.Writer
	tty    bool
	width  func() int

	drawMu     sync.Mutex
	drawn      bool     // the panel is on screen (TTY only)
	panelLines []string // what was drawn, to compute the rows to erase
	lineOpen   bool     // the last write did not end with a newline

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func newReporter(output io.Writer, tty bool, width func() int) *Reporter {
	return &Reporter{
		channelsSeen: make(map[string]struct{}),
		channelsDone: make(map[string]struct{}),
		start:        time.Now(),
		output:       output,
		tty:          tty,
		width:        width,
	}
}

// New creates a reporter that draws on out every interval.  Nothing is drawn
// until the first stream result arrives, so output that precedes the actual
// work (such as interactive login) is not disturbed.
func New(out *os.File, interval time.Duration) (*Reporter, error) {
	if interval <= 0 {
		return nil, ErrInvalidInterval
	}
	fd := int(out.Fd())
	r := newReporter(out, term.IsTerminal(fd), func() int {
		w, _, err := term.GetSize(fd)
		if err != nil || w < 1 {
			return 80
		}
		return w
	})
	r.stop = make(chan struct{})
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.draw(false)
			case <-r.stop:
				return
			}
		}
	}()
	return r, nil
}

// WithContext attaches the reporter to ctx, see [Options] and [Enabled].
func (r *Reporter) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, contextKey{}, r)
}

// Result counts a stream result.  It is a [stream.OptResultFn] callback, so it
// only sees results that were processed successfully, and never fails.
//
// A channel is done when its last page arrives.  Each channel page reports the
// number of threads it queued (complete threads skipped by resume excluded),
// which adds up to the expected thread total.  A thread is done when its last
// page arrives; a canvas discussion arrives once, already complete.
func (r *Reporter) Result(res stream.Result) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = true
	switch res.Type {
	case stream.RTChannel:
		r.channelsSeen[res.ChannelID] = struct{}{}
		r.threadsExpected += res.ThreadCount
		if res.IsLast {
			r.channelsDone[res.ChannelID] = struct{}{}
		}
	case stream.RTThread:
		if res.IsLast {
			r.threadsDone++
		}
	case stream.RTCanvasThread:
		r.threadsExpected++
		r.threadsDone++
	}
	return nil
}

func (r *Reporter) isActive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

// Stop joins the renderer and prints one final snapshot after all work has
// drained, if any work was reported.  It is safe to call more than once.
func (r *Reporter) Stop() {
	r.stopOnce.Do(func() {
		if r.stop != nil {
			close(r.stop)
			<-r.done
		}
		r.draw(true)
	})
}

// Writer returns a writer for log output that keeps the panel below it.
func (r *Reporter) Writer() io.Writer { return panelWriter{r} }

type panelWriter struct{ r *Reporter }

func (w panelWriter) Write(p []byte) (int, error) {
	r := w.r
	r.drawMu.Lock()
	defer r.drawMu.Unlock()
	had := r.drawn
	r.clear(r.width())
	n, err := r.output.Write(p)
	if len(p) > 0 {
		r.lineOpen = p[len(p)-1] != '\n'
	}
	// A partial line is left alone; the next tick draws once it is finished.
	if had {
		r.drawLocked(false)
	}
	return n, err
}

func bar(done, total, width int) string {
	width = max(0, width)
	filled := 0
	if total > 0 {
		filled = min(width, width*max(0, done)/total)
	}
	return "[" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]"
}

func countLabel(done, total int, discovering bool) string {
	label := fmt.Sprintf("%d/%d", done, total)
	if discovering {
		label += " (discovering)"
	}
	return label
}

func elapsed(d time.Duration) string {
	seconds := int64(d.Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, (seconds/60)%60, seconds%60)
}

// lines returns the compact panel for the given column budget.
func (r *Reporter) lines(width int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	cd, ct := len(r.channelsDone), len(r.channelsSeen)
	td, tt := r.threadsDone, r.threadsExpected
	// Channels still being read may queue more threads.
	discovering := cd < ct
	chCount := countLabel(cd, ct, false)
	thCount := countLabel(td, tt, discovering)
	// Direct thread links (resume -threads) have no channel page, so done may
	// pass expected; the total is unknown then, and a bar would read as full.
	openEnded := td > tt
	if openEnded {
		thCount = fmt.Sprintf("%d done", td)
	}
	const fixedWidth = len("Channels  ") + 2 + 1
	barWidth := max(0, width-fixedWidth-max(ansi.StringWidth(chCount), ansi.StringWidth(thCount)))
	ch := "Channels  " + bar(cd, ct, barWidth) + " " + chCount
	th := "Threads   " + thCount
	if !openEnded {
		th = "Threads   " + bar(td, tt, barWidth) + " " + thCount
	}
	runtime := "Runtime   " + elapsed(time.Since(r.start))
	return []string{ch, th, runtime}
}

// clear removes the previous panel, accounting for terminal reflow after a resize.
// width is the raw current terminal width, not the configured panel budget.
func (r *Reporter) clear(width int) {
	if r.tty && r.drawn {
		rows := 0
		for _, line := range r.panelLines {
			rows += 1 + strings.Count(ansi.Hardwrap(line, max(1, width), true), "\n")
		}
		fmt.Fprintf(r.output, "\x1b[%dA\r\x1b[J", rows)
		r.drawn = false
		r.panelLines = nil
	}
}

func (r *Reporter) draw(final bool) { r.drawMu.Lock(); defer r.drawMu.Unlock(); r.drawLocked(final) }

// panelWidth caps a terminal panel before its right edge; the redirected final
// snapshot uses the configured width without assuming a physical screen.
func panelWidth(terminalWidth int, tty bool) int {
	if tty {
		return min(80, max(0, terminalWidth-1))
	}
	return 80
}

// drawLocked draws the panel.  It does nothing before the first result, or
// while a log line is unfinished, so the panel never lands mid-line.  When the
// output is not a terminal, only the final snapshot is written, so redirected
// output is not filled with periodic snapshots.
func (r *Reporter) drawLocked(final bool) {
	if !r.isActive() || r.lineOpen || (!r.tty && !final) {
		return
	}
	rawWidth := r.width()
	r.clear(rawWidth)
	width := panelWidth(rawWidth, r.tty)
	lines := r.lines(width)
	rendered := make([]string, 0, len(lines))
	for _, line := range lines {
		line = ansi.Truncate(line, width, "")
		fmt.Fprintln(r.output, line)
		rendered = append(rendered, line)
	}
	r.drawn = r.tty && !final
	if r.drawn {
		r.panelLines = rendered
	}
}
