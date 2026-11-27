// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
)

// events of the synthetic trace: a test function, two of the widget's
// functions, a binding, frame and other scene graph markers, memory, a
// creation and a library binding with a long expression.
const events = `
  <event index="0"><displayname>t</displayname><type>Javascript</type>
    <filename>qrc:/qt-project.org/imports/QtTest/TestCase.qml</filename><line>1</line><column>1</column><details>test_x</details></event>
  <event index="1"><type>Javascript</type><filename>file:///r/widget/contents/code/model.js</filename>
    <line>301</line><column>1</column><details>parse</details></event>
  <event index="2"><type>Javascript</type><filename>file:///r/widget/contents/code/colors.js</filename>
    <line>7</line><column>1</column><details>mix</details></event>
  <event index="3"><type>Binding</type><filename>file:///r/widget/contents/ui/Glyph.qml</filename>
    <line>16</line><column>5</column><details>width: parent.width * 2   +
      1</details><bindingType>0</bindingType></event>
  <event index="4"><type>SceneGraph</type><sgEventType>3</sgEventType></event>
  <event index="5"><type>SceneGraph</type><sgEventType>0</sgEventType></event>
  <event index="6"><type>MemoryAllocation</type><memoryEventType>0</memoryEventType></event>
  <event index="7"><type>Creating</type><filename>qrc:/qt/qml/org/kde/plasma/components/Label.qml</filename>
    <line>1</line><column>1</column><details>QtQuick/Item</details></event>
  <event index="8"><type>Binding</type><filename>qrc:/qt/qml/org/kde/plasma/components/Label.qml</filename>
    <line>28</line><column>5</column><details>` + longExpr + `</details></event>`

const longExpr = "color: Kirigami.Theme.colorSet === Kirigami.Theme.Window ? Kirigami.Theme.textColor : Kirigami.Theme.highlightColor"

// ranges as qmlprofiler writes them: test_x [0, 10] ms holds parse [1, 3]
// (with a binding at [1.5, 2.5]) and mix [4, 5], but the siblings got each
// other's ends: parse lasts 4 ms and mix -1 ms. Frames end at 6 and 9.55 ms;
// a second binding call at [7, 9.5] holds a creation of 0.1 ms.
const ranges = `
  <range startTime="0" duration="10000000" eventIndex="0"/>
  <range startTime="1000000" duration="4000000" eventIndex="1"/>
  <range startTime="1500000" duration="1000000" eventIndex="3"/>
  <range startTime="4000000" duration="-1000000" eventIndex="2"/>
  <range startTime="6000000" eventIndex="4" timing1="1"/>
  <range startTime="6000000" eventIndex="5" timing1="1"/>
  <range startTime="6500000" eventIndex="6" amount="5"/>
  <range startTime="7000000" duration="2500000" eventIndex="3"/>
  <range startTime="7100000" duration="100000" eventIndex="7"/>
  <range startTime="9550000" eventIndex="4" timing1="1"/>
  <range startTime="9600000" duration="200000" eventIndex="8"/>`

func qtd(events, ranges string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<trace version="1.02" traceStart="0" traceEnd="10000000">
 <eventData totalTime="10000000">` + events + `
 </eventData>
 <profilerDataModel>` + ranges + `
 </profilerDataModel>
</trace>
`
}

func runWith(t *testing.T, trace string, args ...string) (int, string, string) {
	t.Helper()

	var out, errb bytes.Buffer

	fsys := fstest.MapFS{"w.qtd": {Data: []byte(trace)}}
	code := run(args, fsys, &out, &errb)

	return code, out.String(), errb.String()
}

func TestRunReport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want []string
		not  []string
	}{
		{
			name: "everything",
			args: []string{"w.qtd"},
			want: []string{
				"trace 10.0 ms, 2 frames, 7 timed ranges (re-paired, 0 left unpaired, 0 crossing)",
				// self = 10 - 2 (parse) - 1 (mix) - 2.5 and 0.2 (bindings)
				"4.300 10.000 1 4.300 4.300 Javascript QtTest/TestCase.qml:1:1 test_x",
				// 1 + (2.5 - 0.1) over two frames; the expression on one line
				"3.400 3.500 2 2.400 2.400 Binding ui/Glyph.qml:16:5 width: parent.width * 2 + 1",
				"1.000 2.000 1 1.000 1.000 Javascript code/model.js:301:1 parse",
				"1.000 1.000 1 1.000 1.000 Javascript code/colors.js:7:1 mix",
				"Binding components/Label.qml:28:5 " + longExpr[:67] + "...",
				"over 1.0 ms of their own in one frame: 2\n  4.300 ms max, over in 1 of 1 frames  Javascript QtTest/TestCase.qml:1:1 test_x\n" +
					"  2.400 ms max, over in 1 of 2 frames  Binding ui/Glyph.qml:16:5",
			},
			not: []string{"QtQuick/Item"},
		},
		{
			name: "filtered",
			args: []string{"-match", "widget/contents/", "-skip", "colors.js", "-n", "1", "-over", "2", "w.qtd"},
			want: []string{"Binding ui/Glyph.qml:16:5", "over 2.0 ms of their own in one frame: 1\n  2.400 ms max, over in 1 of 2 frames  Binding ui/Glyph.qml"},
			not:  []string{"parse", "mix", "test_x", "Label.qml"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			code, out, errs := runWith(t, qtd(events, ranges), tt.args...)
			if code != 0 || errs != "" {
				t.Fatalf("exit %d, stderr %q", code, errs)
			}

			// compared with runs of white space as one space: the table is aligned
			for _, w := range tt.want {
				if !strings.Contains(fields(out), fields(w)) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}

			for _, n := range tt.not {
				if strings.Contains(out, n) {
					t.Errorf("output has %q:\n%s", n, out)
				}
			}
		})
	}
}

func fields(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestRunUnpaired(t *testing.T) {
	t.Parallel()

	// a range whose end comes before its start: the end finds nothing open,
	// the start is never closed
	code, out, _ := runWith(t, qtd(events, `<range startTime="5000000" duration="-2000000" eventIndex="3"/>`), "w.qtd")
	if code != 0 || !strings.Contains(out, "0 timed ranges (re-paired, 2 left unpaired, 0 crossing)") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestRunZeroLengthRangeStaysNested(t *testing.T) {
	t.Parallel()

	// parse [1, 3] ms calls mix, which starts and ends at 2 ms: mix's end
	// must not close parse
	trace := qtd(events, `
  <range startTime="1000000" duration="2000000" eventIndex="1"/>
  <range startTime="2000000" duration="0" eventIndex="2"/>`)

	code, out, _ := runWith(t, trace, "w.qtd")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	for _, w := range []string{
		"2.000 2.000 1 2.000 2.000 Javascript code/model.js:301:1 parse",
		"0.000 0.000 1 0.000 0.000 Javascript code/colors.js:7:1 mix",
		"(re-paired, 0 left unpaired, 0 crossing)",
	} {
		if !strings.Contains(fields(out), fields(w)) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestRunCountsCrossings(t *testing.T) {
	t.Parallel()

	// a binding [1, 3] ms and a function [2, 4] ms overlap without nesting:
	// a trace the re-pairing could not make sense of
	trace := qtd(events, `
  <range startTime="1000000" duration="2000000" eventIndex="3"/>
  <range startTime="2000000" duration="2000000" eventIndex="1"/>`)

	code, out, _ := runWith(t, trace, "w.qtd")
	if code != 0 || !strings.Contains(out, "(re-paired, 0 left unpaired, 1 crossing)") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestRunErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		trace string
		args  []string
		want  string
	}{
		{"no file", "", nil, "usage: qtdtop"},
		{"two files", "", []string{"a", "b"}, "usage: qtdtop"},
		{"bad flag", "", []string{"-n", "x", "w.qtd"}, "invalid value"},
		{"missing file", "", []string{"nope.qtd"}, "qtdtop: open nope.qtd"},
		{"not xml", "<trace></eventData>", []string{"w.qtd"}, "qtdtop: XML syntax error"},
		{"bad event", qtd(`<event index="x"><type>Binding</type></event>`, ""), []string{"w.qtd"}, `qtdtop: strconv.ParseInt: parsing "x"`},
		{"bad event index", qtd(events, `<range eventIndex="x" startTime="1"/>`), []string{"w.qtd"}, "qtdtop: range: event index"},
		{"bad start", qtd(events, `<range eventIndex="1" startTime="x"/>`), []string{"w.qtd"}, "qtdtop: range: start time"},
		{"unknown event", qtd(events, `<range eventIndex="99" startTime="1"/>`), []string{"w.qtd"}, "qtdtop: range: unknown event 99"},
		{"bad duration", qtd(events, `<range eventIndex="1" startTime="1"/>`), []string{"w.qtd"}, "qtdtop: range: duration"},
		{"no events", qtd("", ""), []string{"w.qtd"}, "qtdtop: no events: not a QML profiler trace"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			code, out, errs := runWith(t, tt.trace, tt.args...)
			if code != 2 || out != "" || !strings.Contains(errs, tt.want) {
				t.Fatalf("exit %d, stdout %q, stderr %q; want 2 and %q", code, out, errs, tt.want)
			}
		})
	}
}
