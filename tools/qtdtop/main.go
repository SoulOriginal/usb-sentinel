// SPDX-License-Identifier: GPL-2.0-or-later

// Command qtdtop summarises a QML profiler trace (the .qtd file that
// `qmlprofiler -o` writes): the bindings, JavaScript functions and signal
// handlers that took the most time of their own, with their number of calls,
// their slowest call and the most time they took within one frame.
//
// Usage: qtdtop [-n N] [-match a,b] [-skip c,d] [-over MS] FILE.qtd
//
// FILE is relative to the current directory. Self time is a range's duration
// minus the ranges nested in it; frames end at the scene graph's render-loop
// frames. -match keeps only events whose file name contains one of the
// strings, -skip drops those that contain one. After the table, every listed
// event that took more than -over milliseconds of its own within one frame is
// named, with the number of frames it did so in out of the frames it ran in
// (docs/performance.md, "Widget profile").
//
// The ranges are re-paired first. qmlprofiler (seen with Qt 6.11) writes each
// range's start and event right, but gives the ranges of a nesting group the
// group's end times last-first, so siblings swap ends and about half the
// durations come out negative. Ranges of one type nest properly (they run on
// the engine's thread), so matching each end with the latest open start of
// its type, in time order, restores them.
package main

import (
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
)

// frameMarker is the sgEventType of SceneGraphRenderLoopFrame.
const frameMarker = 3

// timed are the event types whose ranges nest on the QML engine's thread;
// listed are the ones the report shows (creation and compilation only count
// for the self time of what they are nested in).
var (
	timed  = map[string]bool{"Binding": true, "Javascript": true, "HandlingSignal": true, "Creating": true, "Compiling": true}
	listed = map[string]bool{"Binding": true, "Javascript": true, "HandlingSignal": true}
)

// event is one entry of the trace's eventData.
type event struct {
	Index   int    `xml:"index,attr"`
	Type    string `xml:"type"`
	File    string `xml:"filename"`
	Line    int    `xml:"line"`
	Column  int    `xml:"column"`
	Details string `xml:"details"`
	SG      *int   `xml:"sgEventType"`
}

// span is one timed range, in nanoseconds since the trace started.
type span struct {
	start, end int64
	event      int
	self       int64
}

// mark is the start of a range as the file has it: when, and which event.
type mark struct {
	at    int64
	event int
}

// stat sums the spans of one event. frames counts the frames it ran in,
// overFrames those in which it took more than the -over limit.
type stat struct {
	event                          int
	calls, frames, overFrames      int
	self, total, maxCall, maxFrame int64
}

type trace struct {
	events     map[int]event
	starts     map[string][]mark  // range starts by event type
	ends       map[string][]int64 // range ends (start + duration) by event type
	spans      []span             // the re-paired ranges
	unmatched  int                // starts and ends left unpaired
	crossings  int                // re-paired ranges that overlap without nesting
	frames     []int64            // start times of the frame markers
	start, end int64
}

func main() {
	os.Exit(run(os.Args[1:], os.DirFS("."), os.Stdout, os.Stderr))
}

func run(args []string, fsys fs.FS, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("qtdtop", flag.ContinueOnError)
	fl.SetOutput(stderr)
	n := fl.Int("n", 25, "rows to print")
	match := fl.String("match", "", "keep only events whose file name contains one of these (comma-separated)")
	skip := fl.String("skip", "", "drop events whose file name contains one of these (comma-separated)")
	over := fl.Float64("over", 1, "name the events that took more than this many ms of their own in one frame")

	if err := fl.Parse(args); err != nil {
		return 2
	}

	if fl.NArg() != 1 {
		sayf(stderr, "usage: qtdtop [-n N] [-match a,b] [-skip c,d] [-over MS] FILE.qtd\n")

		return 2
	}

	tr, err := load(fsys, fl.Arg(0))
	if err != nil {
		sayf(stderr, "qtdtop: %v\n", err)

		return 2
	}

	limit := int64(*over * 1e6)
	report(stdout, tr, filter(tr.stats(limit), tr.events, split(*match), split(*skip)), *n, limit)

	return 0
}

// sayf writes to a diagnostic stream; a failed write cannot be reported
// anywhere else, so it is dropped.
func sayf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func split(s string) []string {
	if s == "" {
		return nil
	}

	return strings.Split(s, ",")
}

func load(fsys fs.FS, name string) (*trace, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	return read(f)
}

// read parses a .qtd file: its events, then its ranges.
func read(r io.Reader) (*trace, error) {
	tr := &trace{events: map[int]event{}, starts: map[string][]mark{}, ends: map[string][]int64{}}
	d := xml.NewDecoder(r)

	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		if se, ok := tok.(xml.StartElement); ok {
			if err := tr.element(d, se); err != nil {
				return nil, err
			}
		}
	}

	if len(tr.events) == 0 {
		return nil, errors.New("no events: not a QML profiler trace")
	}

	tr.pair()

	return tr, nil
}

// pair rebuilds the ranges of each type from their start and end times (see
// the package comment): in time order, an end closes the latest open start.
// On a tie the start comes first, so a range that starts and ends at the same
// moment stays inside its parent. Two siblings that touch (one ending as the
// next starts) would merge instead; the times alone can't tell these apart,
// and neither showed up in the traces measured (no tie in 445 151 ranges).
func (tr *trace) pair() {
	for typ, starts := range tr.starts {
		ends := tr.ends[typ]

		// stable: of two starts at the same time the file has the outer first
		sort.SliceStable(starts, func(i, j int) bool { return starts[i].at < starts[j].at })
		slices.Sort(ends)

		var open []mark

		for i, j := 0, 0; i < len(starts) || j < len(ends); {
			if i < len(starts) && (j == len(ends) || starts[i].at <= ends[j]) {
				open = append(open, starts[i])
				i++

				continue
			}

			if n := len(open); n > 0 {
				tr.spans = append(tr.spans, span{start: open[n-1].at, end: ends[j], event: open[n-1].event})
				open = open[:n-1]
			} else {
				tr.unmatched++
			}

			j++
		}

		tr.unmatched += len(open)
	}
}

func (tr *trace) element(d *xml.Decoder, se xml.StartElement) error {
	switch se.Name.Local {
	case "trace":
		tr.start, _ = strconv.ParseInt(attr(se, "traceStart"), 10, 64)
		tr.end, _ = strconv.ParseInt(attr(se, "traceEnd"), 10, 64)
	case "event":
		var e event
		if err := d.DecodeElement(&e, &se); err != nil {
			return err
		}

		tr.events[e.Index] = e
	case "range":
		return tr.addRange(se)
	}

	return nil
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}

	return ""
}

func (tr *trace) addRange(se xml.StartElement) error {
	idx, err := strconv.Atoi(attr(se, "eventIndex"))
	if err != nil {
		return fmt.Errorf("range: event index: %w", err)
	}

	start, err := strconv.ParseInt(attr(se, "startTime"), 10, 64)
	if err != nil {
		return fmt.Errorf("range: start time: %w", err)
	}

	e, ok := tr.events[idx]
	if !ok {
		return fmt.Errorf("range: unknown event %d", idx)
	}

	switch {
	case e.SG != nil && *e.SG == frameMarker:
		tr.frames = append(tr.frames, start)
	case timed[e.Type]:
		dur, err := strconv.ParseInt(attr(se, "duration"), 10, 64)
		if err != nil {
			return fmt.Errorf("range: duration: %w", err)
		}

		tr.starts[e.Type] = append(tr.starts[e.Type], mark{at: start, event: idx})
		tr.ends[e.Type] = append(tr.ends[e.Type], start+dur)
	}

	return nil
}

// stats sums the spans per event: calls, self and total time, the slowest
// call, the most self time within one frame and the frames over the limit.
func (tr *trace) stats(over int64) map[int]*stat {
	sort.SliceStable(tr.spans, func(i, j int) bool {
		a, b := tr.spans[i], tr.spans[j]

		return a.start < b.start || a.start == b.start && a.end > b.end
	})
	tr.crossings = selfTimes(tr.spans)
	slices.Sort(tr.frames)

	out := map[int]*stat{}
	inFrame := map[int]int64{}
	frame := 0
	endFrame := func() {
		for e, t := range inFrame {
			st := out[e]
			st.maxFrame = max(st.maxFrame, t)
			st.frames++

			if t > over {
				st.overFrames++
			}
		}

		clear(inFrame)
	}

	for _, s := range tr.spans {
		if f := sort.Search(len(tr.frames), func(i int) bool { return tr.frames[i] > s.start }); f != frame {
			endFrame()

			frame = f
		}

		st := out[s.event]
		if st == nil {
			st = &stat{event: s.event}
			out[s.event] = st
		}

		st.calls++
		st.self += s.self
		st.total += s.end - s.start
		st.maxCall = max(st.maxCall, s.self)
		inFrame[s.event] += s.self
	}

	endFrame()

	return out
}

// selfTimes sets each span's self time: its duration minus the part of each
// span nested in it. Spans are sorted by start, the longer first on a tie. It
// returns how many spans end after the span they start in: ranges of one
// engine thread nest, so after a right re-pairing there are none.
func selfTimes(spans []span) (crossings int) {
	var open []int

	for i := range spans {
		s := &spans[i]
		s.self = s.end - s.start

		for len(open) > 0 && spans[open[len(open)-1]].end <= s.start {
			open = open[:len(open)-1]
		}

		if len(open) > 0 {
			p := &spans[open[len(open)-1]]
			p.self -= min(s.end, p.end) - s.start

			if s.end > p.end {
				crossings++
			}
		}

		open = append(open, i)
	}

	for i := range spans {
		spans[i].self = max(spans[i].self, 0)
	}

	return crossings
}

// filter keeps the listed event types that pass -match and -skip, most self
// time first.
func filter(stats map[int]*stat, events map[int]event, match, skip []string) []*stat {
	var out []*stat

	for _, st := range stats {
		e := events[st.event]
		if listed[e.Type] && (match == nil || containsAny(e.File, match)) && !containsAny(e.File, skip) {
			out = append(out, st)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].self > out[j].self || out[i].self == out[j].self && out[i].event < out[j].event
	})

	return out
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}

	return false
}

func report(w io.Writer, tr *trace, stats []*stat, n int, over int64) {
	sayf(w, "trace %.1f ms, %d frames, %d timed ranges (re-paired, %d left unpaired, %d crossing)\n\n",
		ms(tr.end-tr.start), len(tr.frames), len(tr.spans), tr.unmatched, tr.crossings)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	sayf(tw, "self ms\ttotal ms\tcalls\tmax/call ms\tmax/frame ms\t\n")

	for i, st := range stats {
		if i == n {
			break
		}

		e := tr.events[st.event]
		sayf(tw, "%.3f\t%.3f\t%d\t%.3f\t%.3f\t  %s %s %s\n", ms(st.self), ms(st.total), st.calls, ms(st.maxCall), ms(st.maxFrame),
			e.Type, where(e), what(e.Details))
	}

	_ = tw.Flush()

	var slow []string

	for _, st := range stats {
		if st.overFrames > 0 {
			e := tr.events[st.event]
			slow = append(slow, fmt.Sprintf("  %.3f ms max, over in %d of %d frames  %s %s %s",
				ms(st.maxFrame), st.overFrames, st.frames, e.Type, where(e), what(e.Details)))
		}
	}

	sayf(w, "\nover %.1f ms of their own in one frame: %d\n", ms(over), len(slow))

	for _, s := range slow {
		sayf(w, "%s\n", s)
	}
}

func ms(ns int64) float64 { return float64(ns) / 1e6 }

// where is the event's file (below widget/contents/ for the widget's own,
// else its last two path elements) with line and column.
func where(e event) string {
	f := e.File
	if _, rest, ok := strings.Cut(f, "widget/contents/"); ok {
		f = rest
	} else {
		dir, file := path.Split(f)
		f = path.Join(path.Base(dir), file)
	}

	return fmt.Sprintf("%s:%d:%d", f, e.Line, e.Column)
}

// what is the binding's expression or the function's name on one line, cut
// at 70 characters.
func what(details string) string {
	s := strings.Join(strings.Fields(details), " ")
	if r := []rune(s); len(r) > 70 {
		return string(r[:67]) + "..."
	}

	return s
}
