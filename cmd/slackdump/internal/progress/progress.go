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

	"github.com/rusq/slackdump/v4/internal/network"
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
		return []stream.Option{stream.OptProgress(r.Event)}
	}
	return nil
}

// Enabled reports whether a progress reporter is attached to ctx.
func Enabled(ctx context.Context) bool {
	_, ok := ctx.Value(contextKey{}).(*Reporter)
	return ok
}

type job struct {
	pending, callbacks int
	failed             bool
}
type key struct{ channel, thread string }

// Reporter owns the state and renderer for one run.
type Reporter struct {
	mu                 sync.Mutex
	channels           map[string]*job
	threads            map[key]*job
	waits              map[uint64]time.Time
	nextWait           uint64
	discovering        bool
	channelDiscovering bool
	active             bool // set by the first event; the panel is hidden until then
	start              time.Time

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
		channels:           make(map[string]*job),
		threads:            make(map[key]*job),
		waits:              make(map[uint64]time.Time),
		discovering:        true,
		channelDiscovering: true,
		start:              time.Now(),
		output:             output,
		tty:                tty,
		width:              width,
	}
}

// New creates a reporter that draws on out every interval.  Nothing is drawn
// until the first stream event arrives, so output that precedes the actual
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

// WithContext attaches the reporter and its rate-limit observer to ctx.
func (r *Reporter) WithContext(ctx context.Context) context.Context {
	ctx = network.WithRateLimitObserver(ctx, r.observeRateLimit)
	return context.WithValue(ctx, contextKey{}, r)
}

// observeRateLimit records a known retry delay so the panel can show it.  The
// returned function removes it once the wait is over.
func (r *Reporter) observeRateLimit(_ string, delay time.Duration, _, _ bool) func() {
	if delay < 0 {
		return func() {}
	}
	r.mu.Lock()
	r.nextWait++
	id := r.nextWait
	r.waits[id] = time.Now().Add(delay)
	r.mu.Unlock()
	return func() { r.mu.Lock(); delete(r.waits, id); r.mu.Unlock() }
}

// Event records the actual pipeline lifecycle without affecting work scheduling.
func (r *Reporter) Event(e stream.ProgressEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = true
	switch e.Kind {
	case stream.ProgressInputDone:
		if e.Err == nil {
			r.channelDiscovering = false
		}
		return
	case stream.ProgressDiscoveryDone:
		if e.Err == nil {
			r.discovering = false
		}
		return
	}

	var j *job
	switch e.Kind {
	case stream.ProgressChannelQueued, stream.ProgressChannelDone:
		j = r.channels[e.ChannelID]
		if j == nil && e.Kind == stream.ProgressChannelQueued {
			j = new(job)
			r.channels[e.ChannelID] = j
		}
	case stream.ProgressThreadQueued, stream.ProgressThreadDone:
		k := key{e.ChannelID, e.ThreadTS}
		j = r.threads[k]
		if j == nil && e.Kind == stream.ProgressThreadQueued {
			j = new(job)
			r.threads[k] = j
		}
	case stream.ProgressResultQueued, stream.ProgressResultProcessed:
		if e.ThreadTS == "" {
			j = r.channels[e.ChannelID]
		} else {
			j = r.threads[key{e.ChannelID, e.ThreadTS}]
		}
	}
	if j == nil {
		return
	}
	switch e.Kind {
	case stream.ProgressChannelQueued, stream.ProgressThreadQueued:
		j.pending++
	case stream.ProgressChannelDone, stream.ProgressThreadDone:
		j.pending--
		j.failed = j.failed || e.Err != nil
	case stream.ProgressResultQueued:
		j.callbacks++
	case stream.ProgressResultProcessed:
		if j.callbacks > 0 {
			j.callbacks--
		}
		j.failed = j.failed || e.Err != nil
	}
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

func count[K comparable](jobs map[K]*job) (done, failed int) {
	for _, j := range jobs {
		if j.failed {
			failed++
		} else if j.pending == 0 && j.callbacks == 0 {
			done++
		}
	}
	return
}

func bar(done, total, width int) string {
	width = max(0, width)
	filled := 0
	if total > 0 {
		filled = width * done / total
	}
	return "[" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]"
}

func countLabel(done, total, failed int, discovering bool) string {
	label := fmt.Sprintf("%d/%d", done, total)
	if discovering {
		label += " (discovering)"
	}
	if failed > 0 {
		label += fmt.Sprintf("; %d failed", failed)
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
	cd, cf := count(r.channels)
	td, tf := count(r.threads)
	chCount := countLabel(cd, len(r.channels), cf, r.channelDiscovering)
	thCount := countLabel(td, len(r.threads), tf, r.discovering)
	const fixedWidth = len("Channels  ") + 2 + 1
	barWidth := max(0, width-fixedWidth-max(ansi.StringWidth(chCount), ansi.StringWidth(thCount)))
	ch := "Channels  " + bar(cd, len(r.channels), barWidth) + " " + chCount
	th := "Threads   " + bar(td, len(r.threads), barWidth) + " " + thCount
	runtime := "Runtime   " + elapsed(time.Since(r.start))
	if len(r.waits) > 0 {
		var earliest time.Time
		for _, until := range r.waits {
			if earliest.IsZero() || until.Before(earliest) {
				earliest = until
			}
		}
		left := time.Until(earliest).Round(time.Second)
		if left < 0 {
			left = 0
		}
		runtime += fmt.Sprintf(" | %d rate-limited, retry in %s", len(r.waits), left)
	}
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

// drawLocked draws the panel.  It does nothing before the first event, or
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
