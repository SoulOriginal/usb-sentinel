// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-perf
// The widget's wall-clock budgets (docs/performance.md): the view-model pass
// on 100 devices, 200 single-device updates of a 100-device list, the
// question -> outcome -> list page switches, pressing an answer (the lock),
// the error note after a failed answer, pressing an action on the outcome
// page and on the list (its lock), and what one enabled change costs per kind
// of button. They time real work, so they want
// a quiet machine; `make widget-test` asserts no time at all. Every number is
// logged as a "perf:" line. Date.now() has a 1 ms resolution: medians of
// single updates are whole milliseconds, means of batches are finer. QtTest
// runs the functions in name order: the pure view-model pass first, on a
// fresh heap.
pragma ComponentBehavior: Bound
import QtQuick
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../contents/ui"
import "../contents/code/model.js" as Model

Item {
    id: root

    width: 650
    height: 500

    // Breeze Dark, as in tst_views.qml
    Kirigami.Theme.inherit: false
    Kirigami.Theme.colorSet: Kirigami.Theme.Window
    Kirigami.Theme.backgroundColor: "#202326"
    Kirigami.Theme.textColor: "#fcfcfc"
    Kirigami.Theme.disabledTextColor: "#a1a9b1"
    Kirigami.Theme.highlightColor: "#3daee9"
    Kirigami.Theme.negativeTextColor: "#da4453"
    Kirigami.Theme.neutralTextColor: "#f67400"
    Kirigami.Theme.positiveTextColor: "#27ae60"

    Rectangle {
        anchors.fill: parent
        color: Kirigami.Theme.backgroundColor
    }

    // Stands in for Backend.qml (FakeBackend.qml).
    FakeBackend {
        id: fake
    }

    Component {
        id: fullComp
        FullRepresentation {}
    }

    // the lock's cost per control: Plasma's flat ToolButton and the widget's own
    Component {
        id: lockBench
        Column {
            readonly property alias plasma: plasmaButton
            readonly property alias flat: flatButton
            readonly property alias answer: answerButton
            width: 600
            ButtonStyle {
                id: style
            }
            PlasmaComponents3.ToolButton {
                id: plasmaButton
                text: "More choices"
                icon.source: Qt.resolvedUrl("../contents/icons/down.svg")
                icon.width: Kirigami.Units.iconSizes.small
                icon.height: Kirigami.Units.iconSizes.small
            }
            FlatToolButton {
                id: flatButton
                buttonStyle: style
                text: "More choices"
                icon.source: Qt.resolvedUrl("../contents/icons/down.svg")
                icon.width: Kirigami.Units.iconSizes.small
                icon.height: Kirigami.Units.iconSizes.small
            }
            AnswerButton {
                id: answerButton
                width: 600
                colors: style
                title: "Always allow file transfer"
                hint: "Nimbus Phone connects in this mode from now on"
            }
        }
    }

    // raw, fx, make, settle, feed, same, median, hundred, expandRow: ViewTestCase.qml
    ViewTestCase {
        id: tc
        name: "perf"
        fullComponent: fullComp
        host: root
        backend: fake

        // ---------------------------------------------------------------- budgets (ms)
        readonly property real viewModelBudget: 5      // parse + view-model pass, 100 devices, median
        readonly property real updateBudget: 4         // one changed device in a 100-device list, median
        readonly property real switchBudget: 16        // question -> outcome, outcome -> list, median each
        readonly property real transitionBudget: 4     // an answer or action pressed, the error note appearing, median each

        function sum(list) {
            return list.reduce(function (a, b) { return a + b }, 0)
        }
        // the device rows the list has created, by index
        function delegates(list) {
            const out = {}
            for (let i = 0; i < list.count; i++) {
                const r = list.itemAtIndex(i)
                if (r !== null)
                    out[i] = r
            }
            return out
        }

        // ---------------------------------------------------------------- view-model
        function test_1_view_model_100_devices() {
            const text = JSON.stringify(hundred())
            function once() {
                const r = Model.parse(text)
                Model.nextView(null, r.s, true)
                Model.trayState(r.s)
                Model.sections(r.s, false)
                Model.footer(r.s)
            }
            verify(Model.parse(text).ok)
            for (let w = 0; w < 10; w++)
                once()
            gc()
            // 25 timed runs of 4 passes each: a mean per pass, then their median
            const runs = []
            for (let i = 0; i < 25; i++) {
                const t0 = Date.now()
                for (let j = 0; j < 4; j++)
                    once()
                runs.push((Date.now() - t0) / 4)
            }
            const m = median(runs)
            console.log("perf: parse + view-model, 100 devices: median " + m.toFixed(2) + " ms, min "
                        + Math.min.apply(null, runs).toFixed(2) + ", max " + Math.max.apply(null, runs).toFixed(2)
                        + " over " + runs.length + " runs of 4")
            verify(m < viewModelBudget, "median " + m + " ms must be < " + viewModelBudget + " ms")
        }

        // ---------------------------------------------------------------- list updates
        function test_2_list_updates_in_place_100_devices() {
            const base = hundred()
            // the 100-device snapshot lands on the list page as it stands with
            // nothing connected (mockup f): the same page, filled in place
            const f = make(fx("f"))
            compare(f.pageName, "empty")
            const page = f.currentPage
            const list = page.listView
            gc()
            const t0 = Date.now()
            f.snapshot = base
            list.forceLayout()
            const first = Date.now() - t0
            settle(f)
            compare(f.pageName, "list")
            same(f.currentPage, page, "the list page")
            compare(list.count, 100)
            const open = expandRow(page, 0)
            const before = delegates(list)
            verify(Object.keys(before).length > 1, "the list shows several rows")
            // 200 snapshots, one device changed in each: its state, or one of its modes' decision
            const text = JSON.stringify(base)
            const snaps = []
            const changed = {}
            for (let k = 0; k < 200; k++) {
                const s = JSON.parse(text)
                const i = (5 + 3 * k) % 100 === 1 ? 2 : (5 + 3 * k) % 100
                const d = s.devices[i]
                if (k % 2 === 0 && d.connected)
                    d.connected.state = k % 4 === 0 ? "blocked" : "allowed"
                else
                    d.modes[1].decision = k % 4 === 1 ? "always-blocked" : "always-allowed"
                changed[d.key] = true
                snaps.push(s)
            }
            gc()
            const times = []
            for (let k = 0; k < 200; k++) {
                const t1 = Date.now()
                f.snapshot = snaps[k]
                list.forceLayout()
                times.push(Date.now() - t1)
            }
            const m = median(times)
            console.log("perf: list update, 100 devices, one changed: median " + m + " ms, mean "
                        + (sum(times) / times.length).toFixed(2) + " ms, max " + Math.max.apply(null, times)
                        + " ms over " + times.length + " snapshots; the first 100-device snapshot: " + first + " ms")
            // no row was recreated: every row the list had is still there, unchanged rows included
            const after = delegates(list)
            let unchanged = 0
            for (const i in before) {
                same(after[i], before[i], "row " + i)
                if (changed[before[i].key] !== true)
                    unchanged++
            }
            verify(unchanged > 0, "some rows stayed unchanged")
            compare(Object.keys(after).length, Object.keys(before).length)
            same(page.rowAt(0), open, "the expanded row")
            verify(open.expanded)
            same(f.currentPage, page, "f.currentPage")
            verify(m < updateBudget, "median per update " + m + " ms must be < " + updateBudget + " ms")
        }

        // ---------------------------------------------------------------- page switches
        function test_3_page_switches() {
            const qa = fx("a")
            const oi = fx("i")
            const ld = fx("d")
            const f = make(qa)
            const toOutcome = []
            const toList = []
            for (let k = 0; k < 20; k++) {
                feed(f, qa)
                compare(f.pageName, "question")
                gc()
                let t0 = Date.now()
                f.snapshot = oi
                waitForItemPolished(f.currentPage)
                toOutcome.push(Date.now() - t0)
                compare(f.pageName, "outcome")
                settle(f)
                t0 = Date.now()
                f.snapshot = ld
                waitForItemPolished(f.currentPage)
                toList.push(Date.now() - t0)
                compare(f.pageName, "list")
                settle(f)
                // back to a fresh question for the next round
                f.expanded = false
                settle(f)
                f.expanded = true
                settle(f)
            }
            const mo = median(toOutcome)
            const ml = median(toList)
            console.log("perf: page switch question -> outcome: median " + mo + " ms, max " + Math.max.apply(null, toOutcome)
                        + " ms; outcome -> list: median " + ml + " ms, max " + Math.max.apply(null, toList) + " ms ("
                        + toOutcome.length + " rounds)")
            verify(mo < switchBudget, "question -> outcome median " + mo + " ms must be < " + switchBudget + " ms")
            verify(ml < switchBudget, "outcome -> list median " + ml + " ms must be < " + switchBudget + " ms")
        }

        // ---------------------------------------------------------------- answer press and error note
        // On fresh popups at 650 and 400 px: press the primary answer (every
        // other control locks), then the snapshot with its failure arrives
        // (the error note with Try again and Copy error details). Each is timed
        // until the page is polished.
        function test_4_answer_press_and_error_note() {
            const press = []
            const note = []
            for (const w of [650, 400]) {
                for (let k = 0; k < 10; k++) {
                    const f = make(fx("a"), w)
                    const a0 = findChild(f.currentPage, "answer-0")
                    gc()
                    let t0 = Date.now()
                    a0.clicked()
                    waitForItemPolished(f.currentPage)
                    press.push(Date.now() - t0)
                    verify(f.answersLocked)
                    verify(!findChild(f.currentPage, "answer-1").enabled)
                    verify(!findChild(f.currentPage, "moreToggle").enabled)
                    tryCompare(f, "request", 3)
                    const failed = fx("k")
                    gc()
                    t0 = Date.now()
                    f.snapshot = failed
                    waitForItemPolished(f.currentPage)
                    note.push(Date.now() - t0)
                    const box = findChild(f.currentPage, "resultNote")
                    verify(box.visible)
                    compare(box.kind, "error")
                    verify(box.actionButton("retry").visible)
                    verify(findChild(f.currentPage, "answer-1").enabled)
                    f.destroy()
                    wait(0)
                }
            }
            const mp = median(press)
            const mn = median(note)
            console.log("perf: pressing an answer: median " + mp + " ms, max " + Math.max.apply(null, press)
                        + " ms; the error note: median " + mn + " ms, max " + Math.max.apply(null, note) + " ms ("
                        + press.length + " popups at 650 and 400 px)")
            verify(mp < transitionBudget, "pressing an answer: median " + mp + " ms must be < " + transitionBudget + " ms")
            verify(mn < transitionBudget, "the error note: median " + mn + " ms must be < " + transitionBudget + " ms")
        }

        // ---------------------------------------------------------------- one enabled change per control
        // Locking the answers disables every control that could send another
        // request (docs/performance.md, "Answer lock"). Logged, and the
        // widget's own lockable controls must cost less than half of Plasma's
        // flat ToolButton, timed side by side in the same run.
        function test_5_enabled_change_per_control() {
            const bench = createTemporaryObject(lockBench, root)
            verify(bench !== null)
            wait(0)
            function flip(item) {
                for (let i = 0; i < 4; i++)
                    item.enabled = !item.enabled
                const t0 = Date.now()
                for (let i = 0; i < 100; i++)
                    item.enabled = !item.enabled
                return (Date.now() - t0) * 1000 / 100
            }
            const plasma = [], flat = [], answer = []
            for (let r = 0; r < 3; r++) {
                plasma.push(flip(bench.plasma))
                flat.push(flip(bench.flat))
                answer.push(flip(bench.answer))
            }
            const p = median(plasma)
            const f = median(flat)
            const a = median(answer)
            console.log("perf: one enabled change: Plasma flat ToolButton " + p + " us, FlatToolButton " + f + " us, AnswerButton "
                        + a + " us (medians of 3 x 100 changes)")
            verify(f < p / 2, "FlatToolButton " + f + " us, Plasma's " + p + " us")
            verify(a < p / 2, "AnswerButton " + a + " us, Plasma's ToolButton " + p + " us")
        }

        // ---------------------------------------------------------------- actions on the outcome page and the list
        // A press locks the page's other actions until the result comes
        // (docs/performance.md, "Action lock"). Each round is a fresh popup;
        // the press is timed until the page is polished.
        function timePress(build, press, rounds) {
            const t = []
            for (let k = 0; k < rounds; k++) {
                const f = build()
                gc()
                const t0 = Date.now()
                press(f)
                waitForItemPolished(f.currentPage)
                t.push(Date.now() - t0)
                verify(f.actionsLocked, "locked after the press")
                verify(f.currentPage.locked, "the page shows the lock")
                f.destroy()
                wait(0)
            }
            return t
        }
        function test_6_action_press_on_the_outcome_page() {
            const t = timePress(function () {
                const f = make(fx("a"))
                feed(f, fx("i"))
                compare(f.pageName, "outcome")
                return f
            }, function (f) { f.currentPage.actionButton(0).clicked() }, 20)
            const m = median(t)
            console.log("perf: pressing Undo on the outcome page: median " + m + " ms, max " + Math.max.apply(null, t) + " ms ("
                        + t.length + " popups)")
            verify(m < transitionBudget, "outcome action press: median " + m + " ms must be < " + transitionBudget + " ms")
        }
        function test_7_row_action_press() {
            const t = timePress(function () {
                const f = make(fx("d"))
                compare(f.pageName, "list")
                return f
            }, function (f) { f.currentPage.rowAt(2).defaultAction.trigger() }, 20)
            const m = median(t)
            console.log("perf: pressing a row's action, fixture d: median " + m + " ms, max " + Math.max.apply(null, t) + " ms ("
                        + t.length + " popups)")
            verify(m < transitionBudget, "row action press (d): median " + m + " ms must be < " + transitionBudget + " ms")
        }
        function test_8_row_action_press_100_devices() {
            const base = hundred()
            const t = timePress(function () {
                const f = make(base)
                compare(f.currentPage.listView.count, 100)
                return f
            }, function (f) { f.currentPage.rowAt(1).defaultAction.trigger() }, 10)
            const m = median(t)
            console.log("perf: pressing a row's action, 100 devices: median " + m + " ms, max " + Math.max.apply(null, t) + " ms ("
                        + t.length + " popups)")
            verify(m < transitionBudget, "row action press (100 devices): median " + m + " ms must be < " + transitionBudget + " ms")
        }
    }
}
