// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-test (one file by hand: README.md, Development; never on a real session bus)
// Loads FullRepresentation (and the tray icon) with a fake backend for every
// fixture and checks pages, texts, keyboard behaviour, plain text, widths and
// in-place updates.
pragma ComponentBehavior: Bound
import QtQuick
import QtTest
import org.kde.kirigami as Kirigami
import "../contents/ui"
import "../contents/code/glyphs.js" as Glyphs
import "../contents/code/model.js" as Model
import "../contents/code/trayicon.js" as TrayIcon

Item {
    id: root

    width: 650
    height: 500

    // Breeze Dark, set explicitly: an offscreen run doesn't load the Plasma colour scheme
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
    // pinned from the start, as main.qml's binding gives it (no change signal)
    Component {
        id: pinnedFullComp
        FullRepresentation {
            pinned: true
        }
    }
    Component {
        id: compactComp
        CompactRepresentation {}
    }
    Component {
        id: builtinActionComp
        BuiltinAction {}
    }
    Component {
        id: iconComp
        Kirigami.Icon {
            width: 22
            height: 22
            fallback: ""
        }
    }
    // another application's window: activating it takes keyboard focus from the popup
    Window {
        id: otherWindow
        transientParent: null
        width: 40
        height: 40
        visible: false
    }
    // a panel with a colour set of its own, as Plasma gives the tray icon
    Component {
        id: panelComp
        Rectangle {
            property color text: "#fcfcfc"
            property color neutral: "#f67400"
            width: 44
            height: 44
            Kirigami.Theme.inherit: false
            Kirigami.Theme.colorSet: Kirigami.Theme.Window
            Kirigami.Theme.backgroundColor: color
            Kirigami.Theme.textColor: text
            Kirigami.Theme.neutralTextColor: neutral
        }
    }
    TextEdit {
        id: pasteBuffer
        visible: false
        textFormat: TextEdit.PlainText
    }
    SignalSpy {
        id: builtinSpy
        signalName: "showBuiltinRequested"
    }
    SignalSpy {
        id: toggleSpy
        signalName: "toggled"
    }
    SignalSpy {
        id: collapseSpy
        signalName: "collapseRequested"
    }
    SignalSpy {
        id: reopenSpy
        signalName: "reopenRequested"
    }

    // raw, fx, make, stackOf, settle, feed, same, median, hundred, expandRow: ViewTestCase.qml
    ViewTestCase {
        id: tc
        name: "views"
        fullComponent: fullComp
        host: root
        backend: fake

        readonly property string phoneKey: "1a2b%00NP7EXAMPLE001"
        readonly property string mark: "<b>Evil</b> <i>&amp;</i> "

        // ---------------------------------------------------------------- helpers
        function hhmm(ts) {
            const d = new Date(ts * 1000)
            return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2)
        }
        function child(f, name) {
            return findChild(f.currentPage, name)
        }
        function clickItem(item) {
            verify(item !== null, "item to click")
            verify(item.visible, "visible: " + item.objectName)
            mouseClick(item)
            wait(0)
        }
        function clipboardText() {
            pasteBuffer.text = ""
            pasteBuffer.paste()
            return pasteBuffer.text
        }
        function lastCall() {
            return fake.calls.length ? fake.calls[fake.calls.length - 1] : null
        }
        function texts(item, out) {
            if (!item)
                return out
            if (item.textFormat !== undefined && typeof item.text === "string")
                out.push(item)
            const kids = item.children
            for (let i = 0; i < kids.length; i++)
                texts(kids[i], out)
            return out
        }
        function marked(name) {
            const s = fx(name)
            s.devices.forEach(function (d) { d.name = tc.mark + d.name })
            s.activity.forEach(function (a) { a.text = tc.mark + a.text })
            return s
        }
        // the service answers the request in flight with success (one request at a time)
        function complete(f, name) {
            tryVerify(function () { return f.request > 0 }, 2000)
            const s = fx(name)
            s.results.push({request: f.request, ok: true, cancelled: false, message: "", at: 1764061300, undoable: false, steps: 1, done: 1})
            feed(f, s)
            verify(!f.actionsLocked, "unlocked after the result")
        }

        // ---------------------------------------------------------------- question page
        function test_a_question_page() {
            const f = make(fx("a"))
            compare(f.pageName, "question")
            compare(child(f, "heading").text, "Allow Nimbus Phone to connect for file transfer?")
            compare(child(f, "consequence").text,
                    "It’s blocked until you choose. If allowed, this computer can open the phone’s files and photos.")
            compare(child(f, "context").text, "USB tethering is already always allowed for this phone.")
            const a0 = child(f, "answer-0")
            compare(a0.text, "Always allow file transfer")
            compare(a0.hint, "Nimbus Phone connects in this mode from now on")
            verify(a0.primary)
            verify(findChild(a0, "keyHint").visible)
            compare(findChild(a0, "keyHint").text, "Enter")
            compare(child(f, "answer-1").text, "Allow until unplugged")
            compare(child(f, "answer-1").hint, "Asks again the next time it’s plugged in")
            compare(child(f, "answer-2").text, "Keep blocked")
            compare(child(f, "answer-2").hint, "Nothing is saved, asks again next time")
            verify(!findChild(child(f, "answer-1"), "keyHint").visible)
            compare(child(f, "answer-3"), null)
            compare(child(f, "meta").text, "Plugged in at " + hhmm(1764061140) + ", port 1-3")
            compare(child(f, "moreToggle").text, "More choices")
            compare(findChild(child(f, "footer"), "footerText").text, "Also connected: Wireless Receiver")
            compare(findChild(child(f, "footer"), "footerAction").text, "Show all devices")
            verify(!child(f, "modeNote").visible)
            verify(!child(f, "riskNote").visible)
            verify(!child(f, "resultNote").visible)
            verify(!child(f, "gate").visible)
            // focus lands on the safe primary answer
            tryVerify(function () { return a0.activeFocus })
        }
        function test_enter_triggers_the_primary_answer_on_a() {
            const f = make(fx("a"))
            tryVerify(function () { return child(f, "answer-0").activeFocus })
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowMode")
            compare(fake.calls[0].signature, "u")
            compare(fake.calls[0].args[0], 27)
        }
        function test_up_and_down_move_between_answers() {
            const f = make(fx("a"))
            tryVerify(function () { return child(f, "answer-0").activeFocus })
            keyClick(Qt.Key_Down)
            verify(child(f, "answer-1").activeFocus)
            keyClick(Qt.Key_Down)
            verify(child(f, "answer-2").activeFocus)
            keyClick(Qt.Key_Up)
            verify(child(f, "answer-1").activeFocus)
            compare(fake.calls.length, 0)
        }
        // ---------------------------------------------------------------- keyboard focus
        // the user is working in another window
        function deactivate() {
            otherWindow.visible = true
            otherWindow.requestActivate()
            tryVerify(function () { return !root.Window.active }, 2000)
        }
        function reactivate() {
            root.Window.window.requestActivate()
            tryVerify(function () { return root.Window.active }, 2000)
        }
        function cleanup() {
            if (otherWindow.visible) {
                otherWindow.visible = false
                reactivate()
            }
        }
        function hintOn(b) {
            return findChild(b, "keyHint").visible
        }
        function test_open_focuses_the_default_answer() {
            const f = make(fx("a"))
            f.expanded = false
            wait(0)
            f.expanded = true
            const a0 = child(f, "answer-0")
            tryVerify(function () { return a0.activeFocus })
            verify(a0.visualFocus, "keyboard focus look")
            verify(hintOn(a0))
            // other pages: their first control
            const g = make(fx("g"))
            g.expanded = false
            wait(0)
            g.expanded = true
            tryVerify(function () { return child(g, "startButton").activeFocus })
        }
        function test_down_and_enter_answer_with_the_focused_answer() {
            const f = make(fx("a"))
            tryVerify(function () { return child(f, "answer-0").activeFocus })
            keyClick(Qt.Key_Down)
            verify(child(f, "answer-1").activeFocus)
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowOnce")
        }
        function test_enter_hint_and_ring_follow_real_keyboard_focus() {
            const f = make(fx("a"))
            const a0 = child(f, "answer-0"), a1 = child(f, "answer-1")
            tryVerify(function () { return a0.activeFocus })
            verify(hintOn(a0))
            verify(!hintOn(a1))
            // the hint goes where Enter acts
            keyClick(Qt.Key_Down)
            verify(a1.activeFocus)
            verify(hintOn(a1), "hint on the focused answer")
            verify(!hintOn(a0), "no hint on the answer that lost focus")
            // another window is active: no answer gets the keys, none says Enter
            deactivate()
            verify(!a1.activeFocus)
            verify(!hintOn(a0) && !hintOn(a1), "no Enter hint without keyboard focus")
            verify(!findChild(a1, "focusRing").visible, "no focus ring without keyboard focus")
            // back in the popup: focus, ring and hint are where they were
            reactivate()
            verify(a1.activeFocus)
            verify(hintOn(a1))
            verify(findChild(a1, "focusRing").visible, "the ring shows again")
        }
        function test_opened_by_the_user_takes_the_keyboard() {
            const f = make(fx("a"))
            f.expanded = false
            deactivate()
            f.userOpened = true
            f.expanded = true
            const a0 = child(f, "answer-0")
            tryVerify(function () { return root.Window.active }, 2000)
            tryVerify(function () { return a0.activeFocus })
            verify(hintOn(a0))
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowMode")
        }
        function test_auto_open_does_not_request_activation() {
            const f = make(fx("a"))
            f.expanded = false
            deactivate()
            f.userOpened = false
            f.expanded = true
            const a0 = child(f, "answer-0")
            tryVerify(function () { return a0.focus })
            wait(100)
            verify(!root.Window.active, "the popup did not take the keyboard")
            verify(!a0.activeFocus)
            verify(!hintOn(a0), "no Enter hint while the keys go elsewhere")
            // the first click into the popup, or Meta and the tray: the answer has the keys
            reactivate()
            tryVerify(function () { return a0.activeFocus })
            verify(hintOn(a0))
            verify(findChild(a0, "focusRing").visible)
        }
        // Another applet asked for the popup (Show, main.qml's ShowRequested):
        // main.qml makes it the user's own (userOpened, not autoOpened), then
        // expands it. One a device opened is already showing and gets no
        // expandedChanged: it asks for the keyboard itself.
        function test_show_request_on_a_showing_popup_takes_the_keyboard() {
            const f = make(fx("a"))
            f.autoOpened = true
            deactivate()
            const a0 = child(f, "answer-0")
            wait(100)
            verify(!root.Window.active, "a device's popup leaves the keyboard where it is")
            f.userOpened = true
            f.autoOpened = false
            f.showRequested()
            tryVerify(function () { return root.Window.active }, 2000)
            tryVerify(function () { return a0.activeFocus })
            verify(hintOn(a0))
            verify(!f.closing, "the user's own popup does not close itself")
        }
        // a closed popup opens as from a tray click: the request itself
        // activates nothing, the expand that follows does
        function test_show_request_on_a_closed_popup_opens_as_the_users() {
            const f = make(fx("a"))
            f.expanded = false
            deactivate()
            f.userOpened = true
            f.autoOpened = false
            f.showRequested()
            wait(100)
            verify(!root.Window.active, "nothing is activated while closed")
            f.expanded = true
            const a0 = child(f, "answer-0")
            tryVerify(function () { return root.Window.active }, 2000)
            tryVerify(function () { return a0.activeFocus })
            verify(hintOn(a0))
        }
        // ---------------------------------------------------------------- default answer setting
        function test_default_answer_setting_data() {
            return [
                {tag: "until unplugged (the default)", answer: "allow-once", fixture: "a",
                 order: ["Allow until unplugged", "Always allow file transfer", "Keep blocked"], focus: 0, enter: "AllowOnce"},
                {tag: "always allow", answer: "allow-mode", fixture: "a",
                 order: ["Always allow file transfer", "Allow until unplugged", "Keep blocked"], focus: 0, enter: "AllowMode"},
                {tag: "danger keeps Keep blocked", answer: "allow-once", fixture: "c",
                 order: ["Keep blocked", "Always block this device", "Allow until unplugged", "Always allow"], focus: 0, enter: "Dismiss"},
                {tag: "caution keeps Keep blocked", answer: "allow-once", fixture: "caution",
                 order: ["Always allow", "Allow until unplugged", "Keep blocked"], focus: 2, enter: ""}
            ]
        }
        function test_default_answer_setting(data) {
            const f = make(fx(data.fixture), undefined, data.answer)
            for (let i = 0; i < data.order.length; i++)
                compare(child(f, "answer-" + i).title, data.order[i], "answer " + i)
            const focused = child(f, "answer-" + data.focus)
            verify(focused.primary)
            tryVerify(function () { return focused.activeFocus })
            verify(hintOn(focused))
            keyClick(Qt.Key_Return)
            if (data.enter === "") {
                // Keep blocked has the focus but this caution device's allows need a second press;
                // Enter on Keep blocked dismisses
                compare(fake.calls.length, 1)
                compare(fake.calls[0].method, "Dismiss")
            } else {
                compare(fake.calls.length, 1)
                compare(fake.calls[0].method, data.enter)
            }
        }
        function test_default_answer_defaults_to_until_unplugged() {
            const f = createTemporaryObject(fullComp, root, {backend: fake, expanded: true, width: 650, height: 500})
            f.promptGuard = 0
            f.snapshot = fx("a")
            settle(f)
            compare(f.defaultAnswer, "allow-once")
            compare(child(f, "answer-0").title, "Allow until unplugged")
            tryVerify(function () { return child(f, "answer-0").activeFocus })
            // a changed setting reorders the open question in place
            const page = f.currentPage
            f.defaultAnswer = "allow-mode"
            same(f.currentPage, page, "f.currentPage")
            compare(child(f, "answer-0").title, "Always allow file transfer")
        }
        function test_c_danger_gate_and_harmless_enter() {
            const f = make(fx("c"))
            compare(f.pageName, "question")
            compare(child(f, "heading").text, "USB Flash Disk says it’s also a keyboard")
            compare(child(f, "consequence").text, "It reports storage and a keyboard. ID 1234:5678 on port 1-2.")
            verify(child(f, "riskNote").visible)
            compare(child(f, "riskNote").kind, "error")
            compare(child(f, "riskNote").text,
                    "Flash drives don’t type. A device that does can run commands here as if it were you. This is a common attack.")
            compare(child(f, "answer-0").text, "Keep blocked")
            verify(child(f, "answer-0").primary)
            compare(child(f, "answer-1").text, "Always block this device")
            const once = child(f, "answer-2")
            const always = child(f, "answer-3")
            compare(once.text, "Allow until unplugged")
            compare(always.text, "Always allow")
            verify(!once.enabled)
            verify(!always.enabled)
            verify(!once.activeFocusOnTab)
            verify(!child(f, "moreToggle").visible)
            compare(child(f, "gate").text, "I know this device and trust it to type")
            // Enter: the focused answer is Keep blocked, nothing gets allowed
            tryVerify(function () { return child(f, "answer-0").activeFocus })
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "Dismiss")
            compare(fake.calls[0].args[0], 31)
        }
        function test_c_gate_enables_the_allow_answers() {
            const f = make(fx("c"))
            clickItem(child(f, "gate"))
            verify(child(f, "answer-2").enabled)
            verify(child(f, "answer-3").enabled)
            verify(child(f, "answer-2").activeFocusOnTab)
            clickItem(child(f, "answer-2"))
            compare(lastCall().method, "AllowOnce")
            compare(lastCall().args[0], 31)
        }
        function test_caution_allow_needs_two_presses() {
            const f = make(fx("caution"))
            compare(f.pageName, "question")
            verify(child(f, "riskNote").visible)
            compare(child(f, "riskNote").kind, "warning")
            const allow = child(f, "answer-0")
            verify(allow.confirmTwice)
            verify(child(f, "answer-2").primary)            // Keep blocked holds the focus
            tryVerify(function () { return child(f, "answer-2").activeFocus })
            clickItem(allow)
            compare(fake.calls.length, 0)
            verify(allow.armed)
            compare(allow.text, "Press again to allow typing")
            compare(findChild(allow, "answerTitle").text, "Press again to allow typing")
            wait(allow.confirmDelay + 50)
            clickItem(allow)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowMode")
            compare(fake.calls[0].args[0], 33)
        }
        function test_caution_escape_backs_out_of_the_confirmation() {
            const f = make(fx("caution"))
            const once = child(f, "answer-1")
            clickItem(once)
            verify(once.armed)
            once.forceActiveFocus(Qt.TabFocusReason)
            keyClick(Qt.Key_Escape)
            verify(!once.armed)
            compare(once.text, "Allow until unplugged")
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 0)
            verify(once.armed)
        }
        function test_caution_double_click_or_double_enter_does_not_confirm() {
            const f = make(fx("caution"))
            const allow = child(f, "answer-0")
            compare(allow.text, "Always allow")
            mouseDoubleClickSequence(allow)
            wait(50)
            compare(fake.calls.length, 0)
            verify(allow.armed)
            // two quick Enter presses: armed, not confirmed
            const once = child(f, "answer-1")
            once.forceActiveFocus(Qt.TabFocusReason)
            keyClick(Qt.Key_Return)
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 0)
            verify(once.armed)
            // a deliberate second press later confirms
            wait(once.confirmDelay + 50)
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowOnce")
        }
        function test_custom_rule_removal_needs_a_deliberate_second_press() {
            const s = fx("d")
            s.devices[2].customRules = [{id: 31, text: "allow with-interface 08:*:*"}]
            const f = make(s)
            const row = expandRow(f.currentPage, 2)
            const remove = findChild(row.customExpandedViewContentItem, "extraAction")
            compare(remove.text, "Remove this custom rule")
            mouseDoubleClickSequence(remove)
            wait(50)
            compare(fake.calls.length, 0)
            compare(remove.text, "Press again to remove the rule")
            wait(500)
            clickItem(remove)
            compare(lastCall().method, "RemoveRule")
            compare(lastCall().args[0], 31)
        }
        function test_prompt_guard_after_a_new_or_rewritten_question() {
            fake.reset()
            const f = createTemporaryObject(fullComp, root, {backend: fake, expanded: true, width: 650, height: 500,
                                                             defaultAnswer: "allow-mode"})
            compare(f.promptGuard, 400)
            f.snapshot = fx("a")
            // a press right as the question appears was aimed at what was there before
            mouseClick(child(f, "answer-0"))
            compare(fake.calls.length, 0)
            wait(450)
            settle(f)
            // the same prompt rewritten in place for a new mode (b2): guarded again
            f.snapshot = fx("b2")
            wait(0)
            compare(child(f, "answer-0").text, "Always allow photo transfer")
            mouseClick(child(f, "answer-0"))
            compare(fake.calls.length, 0)
            wait(450)
            mouseClick(child(f, "answer-0"))
            compare(fake.calls.length, 1)
            compare(fake.calls[0].method, "AllowMode")
            compare(fake.calls[0].args[0], 29)
        }
        function test_caution_arming_runs_out() {
            const f = make(fx("caution"))
            const once = child(f, "answer-1")
            once.confirmWindow = 50
            clickItem(once)
            verify(once.armed)
            tryVerify(function () { return !once.armed }, 1000)
            compare(once.text, "Allow until unplugged")
            clickItem(once)
            compare(fake.calls.length, 0)
        }
        function test_more_choices_expand_in_place() {
            const f = make(fx("e2"))
            const page = f.currentPage
            verify(!child(f, "more-0").visible)
            clickItem(child(f, "moreToggle"))
            same(f.currentPage, page, "f.currentPage")
            compare(child(f, "moreToggle").text, "Fewer choices")
            verify(child(f, "more-0").visible)
            compare(child(f, "more-0").text, "Always block file transfer")
            compare(child(f, "more-0").hint, "Stays blocked in this mode, no more questions")
            compare(child(f, "more-1").text, "Always allow every mode of Nimbus Phone…")
            compare(child(f, "more-1").hint, "Except keyboard and mouse. Asks for your password twice.")
            verify(child(f, "tool-details").visible)
            compare(child(f, "tool-details").text, "Show details")
            // no rule text in the snapshot: no copy action for it
            compare(child(f, "tool-copyRule"), null)
            clickItem(child(f, "tool-details"))
            compare(clipboardText(), "Nimbus Phone\nID 1a2b:0001\nSerial NP7EXAMPLE001\nMode File transfer (MTP/PTP)\nPlugged in at "
                    + hhmm(1764061140) + ", port 1-3")
            clickItem(child(f, "more-0"))
            compare(lastCall().method, "BlockMode")
            compare(lastCall().args[0], 27)
        }
        function test_copy_rule_text_when_the_snapshot_has_it() {
            const s = fx("a")
            s.devices[0].connected.ruleText = "block id 1a2b:0001 serial \"NP7EXAMPLE001\" name \"Nimbus Phone\""
            const f = make(s)
            clickItem(child(f, "moreToggle"))
            const copy = child(f, "tool-copyRule")
            // opening More choices scrolls the new answers and tools into view (above the footer)
            const footerTop = child(f, "footer").mapToItem(f, 0, 0).y
            tryVerify(function () {
                const p = copy.mapToItem(f, 0, 0)
                return p.y >= 0 && p.y + copy.height <= footerTop
            }, 2000)
            wait(50)
            compare(copy.text, "Copy rule text")
            clickItem(copy)
            compare(clipboardText(), "block id 1a2b:0001 serial \"NP7EXAMPLE001\" name \"Nimbus Phone\"")
        }
        function test_position_when_several_wait() {
            const s = fx("a")
            s.prompts.push({key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question", attentionSeq: 6})
            const f = make(s)
            compare(child(f, "position").text, "1 of 2")
            verify(child(f, "position").visible)
        }

        // ---------------------------------------------------------------- password, cancel, failure
        function test_h_spinner_after_100_ms() {
            const f = make(fx("a"))
            const a0 = child(f, "answer-0")
            // the others are disabled at once, the spinner waits 100 ms. When
            // it shows is taken as it happens, so a slow machine can't make
            // it look late or early (a coarse timer may fire up to 5 % early).
            let busyAt = 0
            const onBusy = function () {
                if (a0.busy && busyAt === 0)
                    busyAt = Date.now()
            }
            a0.busyChanged.connect(onBusy)
            const pressed = Date.now()
            clickItem(a0)
            verify(!child(f, "answer-1").enabled)
            verify(!child(f, "answer-2").enabled)
            tryVerify(function () { return a0.busy }, 1000)
            a0.busyChanged.disconnect(onBusy)
            verify(busyAt - pressed >= 95, "spinner after " + (busyAt - pressed) + " ms")
            verify(findChild(a0, "spinner").visible)
            compare(findChild(a0, "answerTitle").text, "Waiting for your password…")
            compare(findChild(a0, "answerHint").text, "Enter it in the dialog that opened. Cancel there to go back.")
            verify(!findChild(a0, "keyHint").visible)
            feed(f, fx("h"))
            verify(a0.busy)
            verify(!child(f, "answer-1").enabled)
            // the waiting answer keeps its look and the focus, but does nothing
            verify(a0.enabled)
            verify(a0.primary)
            // "every mode" runs two password prompts
            const two = fx("h")
            two.busy.steps = 2
            feed(f, two)
            compare(findChild(a0, "answerTitle").text, "Waiting for password 1 of 2…")
            // pressing again does nothing while it waits
            clickItem(child(f, "answer-1"))
            compare(fake.calls.length, 1)
        }
        function test_h_busy_from_the_snapshot_alone() {
            const f = make(fx("h"))
            const a0 = child(f, "answer-0")
            verify(a0.busy)
            compare(findChild(a0, "answerTitle").text, "Waiting for your password…")
            verify(!child(f, "answer-1").enabled)
            verify(!child(f, "moreToggle").enabled)
        }
        function test_j_cancelled_gives_a_calm_note_and_answers_back() {
            const f = make(fx("a"))
            clickItem(child(f, "answer-1"))
            tryCompare(f, "request", 3)
            feed(f, fx("j"))
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.kind, "info")
            compare(note.text, "Password dialog closed. Nothing was changed.")
            verify(child(f, "answer-0").enabled)
            verify(!child(f, "answer-1").busy)
            // focus goes back to the answer that was pressed, so Enter tries again
            tryVerify(function () { return child(f, "answer-1").activeFocus })
            verify(child(f, "answer-1").visualFocus)
        }
        function test_k_failure_offers_try_again_and_copy() {
            const f = make(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            feed(f, fx("k"))
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.kind, "error")
            compare(note.text, "Couldn’t save the rule. Nimbus Phone is still blocked.")
            const retry = note.actionButton("retry")
            compare(retry.text, "Try again")
            tryVerify(function () { return retry.activeFocus })
            verify(child(f, "answer-1").enabled)
            clickItem(note.actionButton("copy"))
            compare(clipboardText(), "org.usbguard.Error: Cannot append rule")
            clickItem(retry)
            compare(fake.calls.length, 2)
            compare(fake.calls[1].method, "AllowMode")
            compare(fake.calls[1].args[0], 27)
        }
        // A two-step answer whose second step was cancelled: the rule is saved
        // and the device stays blocked until it is plugged in again. The
        // question says so in the service's words, with nothing to try again;
        // Keep blocked then doesn't claim that nothing was saved.
        function test_partial_success_is_explained_on_the_question() {
            const f = make(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            const s = fx("a")
            s.devices[0].modes[1].decision = "always-allowed"
            s.devices[0].modes[1].ruleId = 15
            s.results.push({request: 3, ok: true, cancelled: false, message: "Rule saved; the device stays blocked until you replug it.",
                            at: 1764061240, undoable: false, steps: 2, done: 1})
            feed(f, s)
            compare(f.pageName, "question")
            verify(!f.actionsLocked)
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.kind, "info")
            compare(note.text, "Rule saved; the device stays blocked until you replug it.")
            verify(!note.actionButton("retry").visible)
            const keep = child(f, "answer-2")
            compare(keep.text, "Keep blocked")
            verify(keep.enabled)
            clickItem(keep)
            compare(lastCall().method, "Dismiss")
            tryCompare(f, "request", 4)
            const kept = JSON.parse(JSON.stringify(s))
            kept.prompts = []
            kept.results.push({request: 4, ok: true, cancelled: false, message: "", at: 1764061250, undoable: false, steps: 1, done: 1})
            kept.outcomes = [{key: phoneKey, deviceId: 27, kind: "answered", how: "kept-blocked", mode: "File transfer (MTP/PTP)",
                              request: 4, at: 1764061250}]
            feed(f, kept)
            compare(f.pageName, "outcome")
            compare(child(f, "heading").text, "Nimbus Phone stays blocked")
            compare(child(f, "lede").text, "Blocked for now. This mode is always allowed, so it connects the next time it’s plugged in.")
        }
        // the same from a mode menu on the list page
        function test_partial_success_of_an_action_is_explained() {
            const f = make(fx("d"))
            fake.nextRequest = 20
            f.run({cmd: "SetModeRule", args: ["1a2b:0001:Ab12Cd34", "block"]}, phoneKey)
            tryCompare(f, "request", 20)
            feed(f, withResult("d", {request: 20, ok: true, cancelled: false, message: "Rule saved; the device stays allowed until you unplug it.",
                                     at: 1764061300, undoable: true, steps: 2, done: 1}))
            verify(!f.actionsLocked)
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "info")
            compare(note.text, "Rule saved; the device stays allowed until you unplug it.")
            compare(note.actionButton("retry"), null)
        }
        function test_command_finished_without_a_snapshot_result() {
            const f = make(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            f.commandFinished(3, false, "org.freedesktop.DBus.Error.NoReply")
            tryVerify(function () { return child(f, "resultNote").visible }, 2000)
            compare(child(f, "resultNote").kind, "error")
            verify(child(f, "answer-0").enabled)
        }

        // ---------------------------------------------------------------- outcome page
        function test_i_success_turns_the_question_into_a_statement() {
            const f = make(fx("a"))
            feed(f, fx("i"))
            compare(f.pageName, "outcome")
            compare(child(f, "heading").text, "Nimbus Phone is connected for file transfer")
            compare(child(f, "lede").text, "Always allowed from now on. Other new modes are still asked about.")
            compare(child(f, "modesTitle").text, "Modes this phone has used")
            compare(child(f, "modeTable").count, 2)
            const undo = f.currentPage.actionButton(0)
            compare(undo.text, "Undo")
            clickItem(undo)
            compare(lastCall().method, "Undo")
            compare(lastCall().args[0], 3)
            compare(findChild(child(f, "footer"), "footerText").text, "Also connected: Wireless Receiver")
        }
        // The daemon's own sequence (recorded: fixtures/unplug-sequence.json):
        // asked, then unplugged. The phone has no rule, so the snapshot with
        // its outcome no longer lists it; the outcome page names it and shows
        // its icon from its first frame, before the cross-fade has run.
        function test_recorded_unplug_outcome_page_names_the_device_from_its_first_frame() {
            const steps = unplugSteps()
            const f = make(steps[1])
            compare(f.pageName, "question")
            for (let i = 2; i < steps.length; i++) {
                f.snapshot = steps[i]
                if (f.pageName === "outcome")
                    break
                settle(f)
                compare(child(f, "heading").text, "Nimbus Phone was unplugged")
                compare(child(f, "deviceIcon").name, "phone")
            }
            compare(f.pageName, "outcome")
            // the first frame: the page that fades in already says it all
            compare(child(f, "heading").text, "Nimbus Phone was unplugged")
            compare(child(f, "deviceIcon").name, "phone")
            settle(f)
            compare(child(f, "heading").text, "Nimbus Phone was unplugged")
            compare(child(f, "deviceIcon").name, "phone")
        }
        function test_b_mode_switch_to_a_decided_mode() {
            const f = make(fx("a"))
            feed(f, fx("b"))
            compare(f.pageName, "outcome")
            compare(child(f, "heading").text, "Nimbus Phone is connected for USB tethering")
            compare(child(f, "lede").text, "You always allow this mode for this phone, so there’s nothing to decide.")
            const note = child(f, "switchNote")
            verify(note.visible)
            compare(note.title, "Mode changed: File transfer → USB tethering")
            compare(note.text, "The file transfer question was closed. It will be asked again the next time the phone uses that mode.")
            compare(f.currentPage.actionButton(0).text, "Block now")
            compare(f.currentPage.actionButton(1).text, "Ask each time")
            verify(!child(f, "modeTable").visible)
            clickItem(f.currentPage.actionButton(0))
            compare(lastCall().method, "BlockNow")
            compare(lastCall().args[0], 28)
            complete(f, "b")
            clickItem(f.currentPage.actionButton(1))
            compare(lastCall().method, "RemoveRule")
            compare(lastCall().args[0], 9)
        }
        function test_b2_mode_switch_to_an_undecided_mode_rewrites_in_place() {
            const f = make(fx("a"))
            const page = f.currentPage
            const a0 = child(f, "answer-0")
            feed(f, fx("b2"))
            compare(f.pageName, "question")
            same(f.currentPage, page, "f.currentPage")
            same(child(f, "answer-0"), a0, "answer-0")
            compare(child(f, "heading").text, "Allow Nimbus Phone to connect for photo transfer?")
            compare(child(f, "consequence").text,
                    "Photo transfer (PTP) is new for this phone. If allowed, this computer can import its photos.")
            verify(child(f, "modeNote").visible)
            compare(child(f, "modeNote").text, "Mode changed: File transfer → Photo transfer. The previous question was replaced.")
            compare(a0.text, "Always allow photo transfer")
            tryVerify(function () { return a0.activeFocus })
        }
        function test_same_prompt_snapshot_keeps_the_page_and_focus() {
            const f = make(fx("a"))
            const page = f.currentPage
            const a1 = child(f, "answer-1")
            a1.forceActiveFocus(Qt.TabFocusReason)
            for (let i = 0; i < 5; i++)
                feed(f, fx("a"))
            same(f.currentPage, page, "f.currentPage")
            same(child(f, "answer-1"), a1, "answer-1")
            verify(a1.activeFocus)
        }

        // ---------------------------------------------------------------- an untouched auto-open closes itself
        // The recorded unplug (fixtures/unplug-sequence.json) as parsed snapshots.
        function unplugSteps() {
            return JSON.parse(raw("unplug-sequence")).steps.filter(st => st.snapshot !== undefined).map(st => {
                const r = Model.parse(JSON.stringify(st.snapshot))
                verify(r.ok, r.error)
                return r.s
            })
        }
        // A popup opened by a device, as main.qml opens it: the pointer is
        // outside it (inside, it would count as a touch), and it collapses
        // when it asks to. A short delay stands in for the 2 s.
        function autoOpen(snapshot, byDevice) {
            mouseMove(root, root.width - 1, root.height - 1)
            const f = make(snapshot, 600)
            compare(f.closeDelay, 2000)
            f.closeDelay = 100
            f.autoOpened = byDevice === undefined ? true : byDevice
            f.collapseRequested.connect(() => { f.expanded = false })
            collapseSpy.clear()
            collapseSpy.target = f
            verify(!f.touched)
            return f
        }
        function test_recorded_unplug_auto_open_closes_itself() {
            const steps = unplugSteps()
            const f = autoOpen(steps[1])
            compare(f.pageName, "question")
            verify(!f.closing)
            // unplugged: the question lingers for the grace period; nothing closes
            feed(f, steps[2])
            compare(f.pageName, "question")
            verify(!f.closing)
            // its outcome: shown, and the close counts down
            f.snapshot = steps[3]
            compare(f.pageName, "outcome")
            compare(child(f, "heading").text, "Nimbus Phone was unplugged")
            verify(f.closing)
            compare(collapseSpy.count, 0)
            collapseSpy.wait(2000)
            compare(collapseSpy.count, 1)
            verify(!f.expanded)
            verify(!f.closing)
        }
        function test_auto_open_closes_itself_after_a_mode_switch() {
            const f = autoOpen(fx("a"))
            f.snapshot = fx("b")
            compare(f.pageName, "outcome")
            verify(f.closing)
            collapseSpy.wait(2000)
            verify(!f.expanded)
        }
        // what keeps it open: a touch now or earlier, the user's own answer,
        // a popup the user opened, another waiting question
        function test_auto_open_stays_open_data() {
            return [
                {tag: "hover on the outcome", touch: "hover", at: "outcome"},
                {tag: "press on the outcome", touch: "press", at: "outcome"},
                {tag: "key on the outcome", touch: "key", at: "outcome"},
                {tag: "hover while asked", touch: "hover", at: "question"},
                {tag: "press while asked", touch: "press", at: "question"},
                {tag: "key while asked", touch: "key", at: "question"},
                {tag: "pinned on the outcome", touch: "pin", at: "outcome"},
                {tag: "pinned while asked", touch: "pin", at: "question"},
                {tag: "the user opened it", byUser: true},
                {tag: "answered: Undo stays reachable", answered: true},
                {tag: "another question waits", waiting: true}
            ]
        }
        function test_auto_open_stays_open(data) {
            const steps = unplugSteps()
            const touchIt = () => {
                if (data.touch === "hover") {
                    mouseMove(f, 300, 60)
                } else if (data.touch === "press") {
                    // a finger on a button: no hover, and the button takes the
                    // touch (no mouse is made of it); it slides off, so nothing
                    // is clicked
                    const control = f.pageName === "question" ? child(f, "answer-1") : child(f, "footerAction")
                    verify(control !== null && control.visible)
                    touchEvent(control).press(0, control, control.width / 2, control.height / 2).commit()
                    verify(f.touched, "pressed")
                    touchEvent(f).move(0, f, 5, 5).commit()
                    touchEvent(f).release(0, f, 5, 5).commit()
                    compare(fake.calls.length, 0)
                } else if (data.touch === "pin") {
                    // the system tray's Keep Open pin (main.qml reads it)
                    f.pinned = true
                } else {
                    keyClick(Qt.Key_Tab)
                }
                verify(f.touched, data.touch)
            }
            const f = autoOpen(steps[1], !data.byUser)
            if (data.at === "question")
                touchIt()
            let last = steps[3]
            if (data.answered) {
                last = fx("i")
            } else if (data.waiting) {
                last = JSON.parse(JSON.stringify(steps[3]))
                last.prompts = [{key: "3c4d%00WR5EXAMPLE001", deviceId: 12, kind: "question", origin: "insert",
                                 previousMode: null, attentionSeq: 9}]
            }
            feed(f, steps[2])
            f.snapshot = last
            compare(f.pageName, "outcome")
            if (data.at === "outcome") {
                verify(f.closing)
                touchIt()
            }
            verify(!f.closing)
            wait(f.closeDelay * 2)
            compare(collapseSpy.count, 0)
            verify(f.expanded)
        }
        // a new question during the countdown shows instead, and closes the
        // same way if it too ends without the user
        function test_auto_open_replug_cancels_the_close() {
            const steps = unplugSteps()
            const f = autoOpen(steps[1])
            feed(f, steps[2])
            f.snapshot = steps[3]
            verify(f.closing)
            // AttentionRequested (main.qml) comes before the snapshot with the question
            f.attentionRequested()
            verify(!f.closing)
            const again = JSON.parse(JSON.stringify(steps[1]))
            again.seq = steps[3].seq + 1
            again.prompts[0].deviceId = 31
            again.prompts[0].attentionSeq += 1
            again.devices[0].connected.id = 31
            again.outcomes = steps[3].outcomes
            f.snapshot = again
            compare(f.pageName, "question")
            verify(!f.closing)
            wait(f.closeDelay * 2)
            compare(collapseSpy.count, 0)
            const ended = JSON.parse(JSON.stringify(steps[3]))
            ended.seq = again.seq + 1
            ended.outcomes.unshift({key: phoneKey, deviceId: 31, kind: "unplugged", how: "", mode: "File transfer (MTP/PTP)",
                                    request: 0, at: steps[3].outcomes[0].at + 10})
            f.snapshot = ended
            compare(f.pageName, "outcome")
            verify(f.closing)
            collapseSpy.wait(2000)
            verify(!f.expanded)
        }
        // A popup that opens already pinned (Keep Open in the system tray)
        // stays open; unpinning it is a touch, so it stays open after that too.
        function test_auto_open_pinned_stays_open() {
            const steps = unplugSteps()
            mouseMove(root, root.width - 1, root.height - 1)
            fake.reset()
            const f = createTemporaryObject(pinnedFullComp, root, {backend: fake, expanded: true, width: 600, height: 500,
                                                                   defaultAnswer: "allow-mode", autoOpened: true})
            verify(f !== null)
            f.promptGuard = 0
            f.closeDelay = 100
            f.collapseRequested.connect(() => { f.expanded = false })
            collapseSpy.clear()
            collapseSpy.target = f
            f.snapshot = steps[1]
            settle(f)
            verify(!f.touched)
            feed(f, steps[2])
            f.snapshot = steps[3]
            compare(f.pageName, "outcome")
            verify(!f.closing)
            f.pinned = false
            verify(f.touched)
            verify(!f.closing)
            wait(f.closeDelay * 2)
            compare(collapseSpy.count, 0)
            verify(f.expanded)
        }
        // opened again (by the user, say) after closing itself: a new popup state
        function test_auto_open_closed_then_reopened_starts_untouched() {
            const steps = unplugSteps()
            const f = autoOpen(steps[1])
            mouseMove(f, 300, 60)
            verify(f.touched)
            f.expanded = false
            verify(!f.touched)
            mouseMove(root, root.width - 1, root.height - 1)
            f.expanded = true
            verify(!f.touched)
        }

        // ---------------------------------------------------------------- the system tray and the password dialog
        // In the system tray (plasma-workspace applets/systemtray) the popup is
        // the tray's own: it hides when another window takes the focus, unless
        // the tray is pinned, and the tray then collapses the applet, its own
        // popup already closed. The polkit agent's password dialog is such a
        // window. main.qml passes inTray and trayOpen (the tray's popup is
        // showing, this applet or another) and opens the popup again on
        // reopenRequested; this does the same.
        function trayPopup(snapshot) {
            const f = make(snapshot)
            f.inTray = true
            f.trayOpen = true
            f.reopenRequested.connect(() => {
                f.expanded = true
                f.trayOpen = true
            })
            reopenSpy.clear()
            reopenSpy.target = f
            return f
        }
        // the password dialog takes the focus: the tray hides its popup, then
        // collapses the applet
        function dialogTakesFocus(f) {
            f.trayOpen = false
            f.expanded = false
        }
        // the service is waiting for the password of request f.request
        function waitingFor(f) {
            const s = fx("h")
            s.busy.request = f.request
            return s
        }
        function test_tray_password_dialog_keeps_the_answer_and_reopens_with_undo() {
            const f = trayPopup(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            feed(f, waitingFor(f))
            dialogTakesFocus(f)
            verify(f.held)
            // nothing opens while the dialog is up, a second password step included
            const two = waitingFor(f)
            two.busy.steps = 2
            two.busy.step = 2
            feed(f, two)
            compare(reopenSpy.count, 0)
            verify(!f.expanded)
            // the password was given: the answer's outcome, Undo focused
            feed(f, fx("i"))
            tryCompare(reopenSpy, "count", 1)
            verify(f.expanded)
            verify(!f.held)
            settle(f)
            compare(f.pageName, "outcome")
            compare(child(f, "heading").text, "Nimbus Phone is connected for file transfer")
            const undo = f.currentPage.actionButton(0)
            compare(undo.text, "Undo")
            tryVerify(function () { return undo.activeFocus })
            clickItem(undo)
            compare(lastCall().method, "Undo")
        }
        function test_tray_password_dialog_cancelled_reopens_on_the_question() {
            const f = trayPopup(fx("a"))
            clickItem(child(f, "answer-1"))
            tryCompare(f, "request", 3)
            dialogTakesFocus(f)
            verify(f.held)
            feed(f, fx("j"))
            tryCompare(reopenSpy, "count", 1)
            settle(f)
            compare(f.pageName, "question")
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.text, "Password dialog closed. Nothing was changed.")
            // the answer that was pressed has the focus again, so Enter tries again
            tryVerify(function () { return child(f, "answer-1").activeFocus })
        }
        function test_tray_password_dialog_failure_reopens_with_try_again() {
            const f = trayPopup(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            dialogTakesFocus(f)
            feed(f, fx("k"))
            tryCompare(reopenSpy, "count", 1)
            settle(f)
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.kind, "error")
            const retry = note.actionButton("retry")
            tryVerify(function () { return retry.activeFocus })
        }
        // an action from another page (Undo here) is held the same way
        function test_tray_password_dialog_keeps_an_actions_note() {
            const f = trayPopup(fx("a"))
            feed(f, fx("i"))
            fake.nextRequest = 10
            clickItem(f.currentPage.actionButton(0))
            tryCompare(f, "request", 10)
            dialogTakesFocus(f)
            verify(f.held)
            feed(f, withResult("i", {request: 10, ok: false, cancelled: true, message: "Password dialog closed. Nothing was changed.",
                                     at: 1764061300, undoable: false, steps: 1, done: 0}))
            tryCompare(reopenSpy, "count", 1)
            settle(f)
            compare(f.pageName, "outcome")
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.text, "Password dialog closed. Nothing was changed.")
        }
        // Closed by the user, or by something the user did in the tray, it
        // stays closed when the request ends.
        function test_tray_closed_by_the_user_stays_closed_data() {
            return [
                // the tray icon: the applet collapses itself, the tray follows
                {tag: "the tray icon", how: "icon"},
                // the press hid the popup first (the panel took the focus), the click came after
                {tag: "the tray icon after the popup hid", how: "icon late"},
                // the tray's own Escape: the tray closes, then collapses the applet
                {tag: "Escape", how: "escape"},
                // the global shortcut or the tray's keyboard: the applet collapses itself
                {tag: "activated", how: "activated"},
                // another applet's icon: the tray's popup stays open, with that applet
                {tag: "another applet's icon", how: "switch"},
                // the dialog closed the popup, then the user opened something else in the tray
                {tag: "another applet while the dialog is up", how: "other later"},
                // pinned, the tray doesn't hide its popup for another window
                {tag: "pinned", how: "pinned"},
                // in a panel of its own, hideOnWindowDeactivate keeps it open
                {tag: "not in the system tray", how: "panel"},
                {tag: "no request waits", how: "idle"}
            ]
        }
        function test_tray_closed_by_the_user_stays_closed(data) {
            const f = trayPopup(fx("a"))
            if (data.how === "panel")
                f.inTray = false
            if (data.how !== "idle") {
                clickItem(child(f, "answer-1"))
                tryCompare(f, "request", 3)
                tryVerify(function () { return child(f, "answer-1").activeFocus })
            }
            if (data.how === "icon") {
                f.userClosed()
                f.expanded = false
                f.trayOpen = false
            } else if (data.how === "icon late") {
                dialogTakesFocus(f)
                f.userClosed()
            } else if (data.how === "escape") {
                keyClick(Qt.Key_Escape)
                dialogTakesFocus(f)
            } else if (data.how === "activated" || data.how === "switch") {
                f.expanded = false
                if (data.how === "activated")
                    f.trayOpen = false
            } else if (data.how === "other later") {
                dialogTakesFocus(f)
                verify(f.held)
                f.trayOpen = true
            } else {
                if (data.how === "pinned")
                    f.pinned = true
                dialogTakesFocus(f)
            }
            verify(!f.held, "held")
            feed(f, fx("i"))
            wait(0)
            compare(reopenSpy.count, 0)
            verify(!f.expanded)
            // closed like any other popup: no outcome kept for it
            compare(f.pageName, "list")
        }
        // the user had the list open when the dialog closed the popup, then
        // closed it: like any closed popup, it opens on the question again
        function test_tray_hold_released_by_the_user_starts_over() {
            const f = trayPopup(fx("a"))
            clickItem(findChild(child(f, "footer"), "footerAction"))
            settle(f)
            compare(f.pageName, "list")
            const s = waitingFor(f)
            s.busy.request = 9
            feed(f, s)
            verify(f.actionsLocked)
            dialogTakesFocus(f)
            verify(f.held)
            compare(f.pageName, "list")
            f.userClosed()
            verify(!f.held)
            compare(f.pageName, "question")
        }
        // the user opened it again while the dialog was up: it is open; when
        // the dialog takes the focus again, it is held again
        function test_tray_opened_again_during_the_dialog() {
            const f = trayPopup(fx("a"))
            clickItem(child(f, "answer-0"))
            tryCompare(f, "request", 3)
            dialogTakesFocus(f)
            verify(f.held)
            f.expanded = true
            f.trayOpen = true
            verify(!f.held)
            compare(f.pageName, "question")
            dialogTakesFocus(f)
            verify(f.held)
            feed(f, fx("i"))
            tryCompare(reopenSpy, "count", 1)
            settle(f)
            compare(f.pageName, "outcome")
        }

        // ---------------------------------------------------------------- actions on other pages
        function withResult(name, r) {
            const s = fx(name)
            s.results.push(r)
            return s
        }
        function test_undo_cancelled_gives_a_calm_note() {
            const f = make(fx("a"))
            feed(f, fx("i"))
            fake.nextRequest = 10
            // Undo has the keyboard focus: Space presses it
            const undo = f.currentPage.actionButton(0)
            tryVerify(function () { return undo.activeFocus })
            keyClick(Qt.Key_Space)
            compare(fake.calls.length, 1)
            compare(lastCall().method, "Undo")
            compare(lastCall().args[0], 3)
            // locked while it waits: a second press opens no second password dialog.
            // The actions are dimmed and the page takes the pointer; keys still
            // reach the button, and run() refuses what they press.
            verify(f.currentPage.locked)
            compare(undo.parent.opacity, 0.45)
            mouseClick(undo)
            verify(undo.activeFocus)
            keyClick(Qt.Key_Space)
            compare(fake.calls.length, 1)
            const note = child(f, "actionNote")
            tryVerify(function () { return note.visible }, 1000)
            compare(note.title, "Waiting for your password…")
            compare(note.text, "Enter it in the dialog that opened. Cancel there to go back.")
            verify(note.busy)
            tryCompare(f, "request", 10)
            feed(f, withResult("i", {request: 10, ok: false, cancelled: true, message: "Password dialog closed. Nothing was changed.",
                                     at: 1764061300, undoable: false, steps: 1, done: 0}))
            verify(note.visible)
            compare(note.kind, "info")
            verify(!note.busy)
            compare(note.text, "Password dialog closed. Nothing was changed.")
            verify(!f.currentPage.locked)
            compare(f.currentPage.actionButton(0).parent.opacity, 1)
        }
        function test_undo_failure_offers_try_again_and_copy() {
            const f = make(fx("a"))
            feed(f, fx("i"))
            fake.nextRequest = 10
            clickItem(f.currentPage.actionButton(0))
            tryCompare(f, "request", 10)
            feed(f, withResult("i", {request: 10, ok: false, cancelled: false, message: "org.usbguard.Error: Cannot remove rule",
                                     at: 1764061300, undoable: false, steps: 1, done: 0}))
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "error")
            compare(note.text, "Couldn’t change the rules. Nimbus Phone is as it was.")
            const retry = note.actionButton("retry")
            tryVerify(function () { return retry.activeFocus })
            const copy = note.actionButton("copy")
            clickItem(copy)
            compare(clipboardText(), "org.usbguard.Error: Cannot remove rule")
            compare(copy.text, "Copied")
            tryCompare(copy, "text", "Copy error details", 3000)
            clickItem(retry)
            compare(fake.calls.length, 2)
            compare(fake.calls[1].method, "Undo")
            compare(fake.calls[1].args[0], 3)
        }
        function test_row_action_waits_then_cancelled_or_failed() {
            const f = make(fx("d"))
            const page = f.currentPage
            const mouse = page.rowAt(2)
            compare(mouse.title, "Gaming Mouse")
            // the row has the keyboard focus: Enter runs its action
            page.listView.currentIndex = 2
            mouse.forceActiveFocus(Qt.TabFocusReason)
            verify(mouse.activeFocus)
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            compare(lastCall().method, "ForgetDevice")
            compare(lastCall().args[0], "3c4d%00GM3EXAMPLE001")
            // the not-connected row shows it's busy; every other row is dimmed, the
            // pointer is taken, and keys still move between the rows, but what
            // they trigger is refused
            verify(mouse.isBusy)
            verify(page.locked)
            compare(mouse.opacity, 1)
            compare(page.rowAt(0).opacity, 0.45)
            mouseClick(page.rowAt(3))
            keyClick(Qt.Key_Down)
            verify(page.rowAt(3).activeFocus, "Down moved to the next row")
            keyClick(Qt.Key_Return)
            compare(fake.calls.length, 1)
            const note = child(f, "actionNote")
            tryVerify(function () { return note.visible && note.busy }, 1000)
            compare(note.title, "Waiting for your password…")
            tryCompare(f, "request", 3)
            feed(f, withResult("d", {request: 3, ok: false, cancelled: true, message: "Password dialog closed. Nothing was changed.",
                                     at: 1764061300, undoable: false, steps: 1, done: 0}))
            compare(note.kind, "info")
            compare(note.text, "Password dialog closed. Nothing was changed.")
            verify(!mouse.isBusy)
            verify(!page.locked)
            compare(page.rowAt(0).opacity, 1)
            // again, and this time it fails
            mouse.defaultAction.trigger()
            tryCompare(f, "request", 4)
            feed(f, withResult("d", {request: 4, ok: false, cancelled: false, message: "org.usbguard.Error: Cannot remove rule",
                                     at: 1764061310, undoable: false, steps: 1, done: 0}))
            compare(note.kind, "error")
            compare(note.text, "Couldn’t change the rules. Gaming Mouse is as it was.")
            clickItem(note.actionButton("retry"))
            compare(lastCall().method, "ForgetDevice")
            compare(fake.calls.length, 3)
        }
        // Forget stopped after removing one of the device's two rules (the second
        // password dialog was closed): the note says how far it got, and Try again
        // sends the same Forget, which the service plans from the rules still there
        function test_row_forget_stopped_part_way() {
            const f = make(fx("d"))
            f.currentPage.rowAt(2).defaultAction.trigger()
            compare(lastCall().method, "ForgetDevice")
            tryCompare(f, "request", 3)
            const why = "Removed 1 of 2 rules. Password dialog closed."
            feed(f, withResult("d", {request: 3, ok: false, cancelled: false, message: why, at: 1764061300, undoable: false, steps: 2, done: 1}))
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "error")
            compare(note.text, "Couldn’t finish: 1 of 2 rules removed. Gaming Mouse still has the rest.")
            clickItem(note.actionButton("copy"))
            compare(clipboardText(), why)
            clickItem(note.actionButton("retry"))
            compare(fake.calls.length, 2)
            compare(lastCall().method, "ForgetDevice")
            compare(lastCall().args[0], "3c4d%00GM3EXAMPLE001")
        }
        // Forget this mode, and the phone comes back in that mode while the password
        // dialog is open: the service ends it as a failure (the mode is in use), and
        // the row's note says so instead of nothing
        function test_forget_mode_in_use_meanwhile_is_reported() {
            const f = make(fx("d"))
            const row = expandRow(f.currentPage, 0)
            const table = findChild(row.customExpandedViewContentItem, "modeTable")
            const menu = table.menuAt(1)
            clickItem(table.menuButton(1))
            tryVerify(function () { return menu.opened })
            compare(menu.itemAt(2).text, "Forget this mode")
            menu.itemAt(2).triggered()
            compare(lastCall().method, "ForgetMode")
            menu.close()
            tryCompare(f, "request", 3)
            const why = "Removed 1 of 1 rules. The device is using this mode now."
            feed(f, withResult("d", {request: 3, ok: false, cancelled: false, message: why, at: 1764061300, undoable: false, steps: 1, done: 1}))
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "error")
            compare(note.text, "Rules removed, but Nimbus Phone is using this mode now, so it stays in the list.")
            clickItem(note.actionButton("copy"))
            compare(clipboardText(), why)
        }
        function test_start_usbguard_failure() {
            const f = make(fx("g"))
            clickItem(child(f, "startButton"))
            compare(lastCall().method, "StartUsbGuard")
            verify(!child(f, "startButton").enabled)
            tryCompare(f, "request", 3)
            feed(f, withResult("g", {request: 3, ok: false, cancelled: false, message: "org.freedesktop.systemd1.NoSuchUnit",
                                     at: 1764061300, undoable: false, steps: 1, done: 0}))
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.text, "Couldn’t start USBGuard. It is still not running.")
            verify(child(f, "startButton").enabled)
        }
        function test_lock_released_when_the_service_goes_away() {
            const f = make(fx("d"))
            f.currentPage.rowAt(2).defaultAction.trigger()
            tryCompare(f, "request", 3)
            verify(f.actionsLocked)
            // the service drops off the bus: no result, no CommandFinished, no error
            f.snapshot = null
            settle(f)
            compare(f.pageName, "no-service")
            verify(!f.actionsLocked)
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "info")
            compare(note.text, "The request got no answer. Nothing was changed.")
            // it comes back, without a result for the old request: everything works again
            feed(f, fx("d"))
            compare(f.pageName, "list")
            verify(!f.currentPage.locked)
            f.currentPage.rowAt(0).defaultAction.trigger()
            compare(lastCall().method, "BlockNow")
        }
        function test_lock_released_when_an_idle_service_has_no_result() {
            const f = make(fx("a"))
            feed(f, fx("i"))
            // the popup's default is guards.js's 5 s; the test waits less
            compare(f.staleAfter, 5000)
            f.staleAfter = 300
            fake.nextRequest = 10
            clickItem(f.currentPage.actionButton(0))
            tryCompare(f, "request", 10)
            // while the service says it is busy with it, the lock holds
            const busy = fx("i")
            busy.busy = {request: 10, step: 1, steps: 1}
            feed(f, busy)
            wait(500)
            verify(f.actionsLocked)
            // idle again but no result for request 10 (it restarted): released after staleAfter
            feed(f, fx("i"))
            verify(f.actionsLocked)
            tryVerify(function () { return !f.actionsLocked }, 2000)
            compare(child(f, "actionNote").text, "The request got no answer. Nothing was changed.")
            verify(!f.currentPage.locked)
        }
        function test_request_id_zero_does_not_lock() {
            const f = make(fx("a"))
            feed(f, fx("i"))
            fake.nextRequest = 0
            clickItem(f.currentPage.actionButton(0))
            tryVerify(function () { return !f.actionsLocked }, 1000)
            const note = child(f, "actionNote")
            verify(note.visible)
            compare(note.kind, "error")
            clickItem(note.actionButton("copy"))
            compare(clipboardText(), "The service answered without a request id (0).")
        }
        function test_answer_lock_released_when_no_result_comes() {
            const f = make(fx("a"))
            f.staleAfter = 300
            clickItem(child(f, "answer-1"))
            tryCompare(f, "request", 3)
            verify(f.answersLocked)
            feed(f, fx("a"))
            tryVerify(function () { return !f.answersLocked }, 2000)
            const note = child(f, "resultNote")
            verify(note.visible)
            compare(note.kind, "info")
            compare(note.text, "The request got no answer. Nothing was changed.")
            verify(child(f, "answer-0").enabled)
        }
        function test_copy_buttons_say_copied() {
            const f = make(fx("e2"))
            clickItem(child(f, "moreToggle"))
            const details = child(f, "tool-details")
            const footerTop = child(f, "footer").mapToItem(f, 0, 0).y
            tryVerify(function () { return details.mapToItem(f, 0, 0).y + details.height <= footerTop }, 2000)
            wait(50)
            clickItem(details)
            compare(details.text, "Copied")
            tryCompare(details, "text", "Show details", 3000)
        }

        // ---------------------------------------------------------------- list, activity, empty, down
        function test_d_list_page() {
            const f = make(fx("d"))
            compare(f.pageName, "list")
            const page = f.currentPage
            compare(child(f, "status").text, "Nothing needs your decision")
            const list = page.listView
            compare(list.count, 4)
            compare(page.rowAt(0).title, "Nimbus Phone")
            compare(page.rowAt(0).subtitle, "USB tethering mode, always allowed")
            compare(page.rowAt(1).title, "Wireless Receiver")
            compare(page.rowAt(1).subtitle, "Mouse and keyboard, always allowed")
            compare(page.rowAt(2).title, "Gaming Mouse")
            compare(page.rowAt(3).title, "USB Flash Disk")
            compare(page.rowAt(3).subtitle, "Storage and keyboard, always blocked")
            verify(String(page.rowAt(3).iconEmblem).indexOf("badge-blocked.svg") > 0)
            compare(page.rowAt(0).defaultAction.text, "Block now")
            compare(page.rowAt(2).defaultAction.text, "Forget")
            compare(page.rowAt(3).defaultAction.text, "Unblock")
            page.rowAt(0).defaultAction.trigger()
            compare(lastCall().method, "BlockNow")
            compare(lastCall().args[0], 28)
            complete(f, "d")
            page.rowAt(2).defaultAction.trigger()
            compare(lastCall().method, "ForgetDevice")
            compare(lastCall().signature, "s")
            compare(lastCall().args[0], "3c4d%00GM3EXAMPLE001")
            complete(f, "d")
            page.rowAt(3).defaultAction.trigger()
            compare(lastCall().method, "RemoveRule")
            compare(lastCall().args[0], 14)
            compare(findChild(child(f, "footer"), "footerText").text,
                    hhmm(1764061200) + "  Nimbus Phone switched to USB tethering, allowed by your rule")
            compare(findChild(child(f, "footer"), "footerAction").text, "Show activity")
        }
        function test_d_expanded_phone_shows_its_mode_table() {
            const f = make(fx("d"))
            const page = f.currentPage
            const row = expandRow(page, 0)
            const table = findChild(row.customExpandedViewContentItem, "modeTable")
            compare(table.count, 2)
            const labels = texts(table, []).filter(function (t) { return t.objectName === "modeLabel" })
            compare(labels[0].text, "USB tethering")
            compare(labels[1].text, "File transfer (MTP/PTP)")
            const decisions = texts(table, []).filter(function (t) { return t.objectName === "decision" })
            compare(decisions[0].text, "Always allowed")
            compare(decisions[1].text, "Asks each time")
            verify(table.marker(0).visible)
            verify(!table.marker(1).visible)
            compare(table.marker(0).text, "in use")
            // the undecided mode's menu: allow or block it without plugging in
            const button = table.menuButton(1)
            verify(button.enabled)
            const menu = table.menuAt(1)
            clickItem(button)
            tryVerify(function () { return menu.opened })
            compare(menu.count, 3)
            compare(menu.itemAt(0).text, "Always allow this mode")
            compare(menu.itemAt(1).text, "Always block this mode")
            compare(menu.itemAt(2).text, "Forget this mode")
            menu.itemAt(0).triggered()
            compare(lastCall().method, "SetModeRule")
            compare(lastCall().signature, "ss")
            compare(lastCall().args.join(","), "1a2b:0001:Ab12Cd34,allow")
            menu.close()
            complete(f, "d")
            // forget the mode that isn't in use: its rule (none here) and its memory
            tryVerify(function () { return !menu.visible })
            clickItem(button)
            tryVerify(function () { return menu.opened })
            menu.itemAt(2).triggered()
            compare(lastCall().method, "ForgetMode")
            compare(lastCall().signature, "ss")
            compare(lastCall().args.join(","), "1a2b%00NP7EXAMPLE001,1a2b:0001:Ab12Cd34")
            menu.close()
            complete(f, "d")
            // the mode in use offers Ask each time (its own rule), never Forget this mode
            tryVerify(function () { return !menu.visible })
            const inUseMenu = table.menuAt(0)
            clickItem(table.menuButton(0))
            tryVerify(function () { return inUseMenu.opened })
            compare(inUseMenu.count, 1)
            compare(inUseMenu.itemAt(0).text, "Ask each time")
            inUseMenu.itemAt(0).triggered()
            compare(lastCall().method, "RemoveRule")
            compare(lastCall().args[0], 9)
            inUseMenu.close()
            complete(f, "d")
            const extra = findChild(row.customExpandedViewContentItem, "extraAction")
            compare(extra.text, "Always allow every mode…")
            clickItem(extra)
            compare(lastCall().method, "AllowDevice")
            compare(lastCall().args[0], 28)
        }
        // the connected mode's marker: "connected, blocked" while the kernel keeps the
        // device blocked, "in use" once it is allowed; the text changes in place,
        // the row and its expanded mode table are kept
        function test_in_use_marker_follows_the_device_state() {
            const s = fx("d")
            s.devices[0].connected.state = "blocked"
            const f = make(s)
            const page = f.currentPage
            const row = expandRow(page, 0)
            const table = findChild(row.customExpandedViewContentItem, "modeTable")
            compare(table.marker(0).text, "connected, blocked")
            verify(table.marker(0).visible)
            compare(table.marker(0).textFormat, Text.PlainText)
            verify(!table.marker(1).visible)
            feed(f, fx("d"))
            same(page.rowAt(0), row, "page.rowAt(0)")
            verify(row.expanded)
            same(findChild(row.customExpandedViewContentItem, "modeTable"), table, "the mode table")
            compare(table.marker(0).text, "in use")
            verify(table.marker(0).visible)
            verify(!table.marker(1).visible)
        }
        // ---------------------------------------------------------------- mode rows in place (review I1)
        function modeTableOf(row) {
            return findChild(row.customExpandedViewContentItem, "modeTable")
        }
        // the phone flips from blocked to allowed: the in-use mode's marker text
        // changes in its own row; neither mode's row is rebuilt
        function test_mode_rows_kept_when_a_mode_changes() {
            const s = fx("d")
            s.devices[0].connected.state = "blocked"
            const f = make(s)
            const row = expandRow(f.currentPage, 0)
            const table = modeTableOf(row)
            const r0 = table.modeRowAt(0), r1 = table.modeRowAt(1)
            const marker0 = table.marker(0), button1 = table.menuButton(1)
            compare(marker0.text, "connected, blocked")
            feed(f, fx("d"))
            same(modeTableOf(row), table, "the mode table")
            same(table.modeRowAt(0), r0, "mode 0's row")
            same(table.modeRowAt(1), r1, "mode 1's row")
            same(table.marker(0), marker0, "mode 0's marker")
            same(table.menuButton(1), button1, "mode 1's menu button")
            compare(marker0.text, "in use")
        }
        // an update to the device that leaves a mode as it was (its other mode is
        // now blocked), or to another device: that mode keeps the keyboard focus
        // on its ⋮ button, and its open menu stays open
        function test_mode_row_keeps_focus_and_open_menu() {
            const f = make(fx("d"))
            const row = expandRow(f.currentPage, 0)
            const table = modeTableOf(row)
            const button = table.menuButton(1), menu = table.menuAt(1)
            const other = fx("d")
            other.devices[0].modes[0].decision = "always-blocked"
            const receiver = fx("d")
            receiver.devices[1].connected.state = "blocked"
            button.forceActiveFocus(Qt.TabFocusReason)
            verify(button.activeFocus)
            feed(f, other)
            same(table.menuButton(1), button, "mode 1's menu button")
            verify(button.activeFocus, "focus stays on the ⋮ button")
            feed(f, receiver)
            verify(button.activeFocus, "and across another device's update")
            clickItem(button)
            tryVerify(function () { return menu.opened })
            feed(f, other)
            same(table.menuAt(1), menu, "mode 1's menu")
            verify(menu.opened, "the menu stays open")
            compare(menu.count, 3)
            menu.close()
        }
        // a mode is added, then another removed: exactly that row comes or goes
        function test_mode_rows_added_and_removed_one_by_one() {
            const f = make(fx("d"))
            const row = expandRow(f.currentPage, 0)
            const table = modeTableOf(row)
            const r0 = table.modeRowAt(0), r1 = table.modeRowAt(1)
            const added = fx("d")
            added.devices[0].modes.push({ref: "1a2b:0003:Cd56Ef78", label: "Android debugging (ADB)", icon: "phone",
                                         productId: "0003", decision: "asks", ruleId: 0, inUse: false, canSetRule: true})
            feed(f, added)
            compare(table.count, 3)
            same(table.modeRowAt(0), r0, "mode 0's row")
            same(table.modeRowAt(1), r1, "mode 1's row")
            compare(findChild(table.modeRowAt(2), "modeLabel").text, "Android debugging (ADB)")
            const r2 = table.modeRowAt(2)
            const removed = fx("d")
            removed.devices[0].modes = [removed.devices[0].modes[0], added.devices[0].modes[2]]
            feed(f, removed)
            compare(table.count, 2)
            same(table.modeRowAt(0), r0, "mode 0's row")
            same(table.modeRowAt(1), r2, "the added mode's row, moved up")
        }
        function test_list_updates_in_place() {
            const f = make(fx("d"))
            const page = f.currentPage
            const phone = expandRow(page, 0)
            const receiver = page.rowAt(1)
            const s = fx("d")
            s.devices[1].connected.state = "blocked"
            s.devices[1].modes[0].decision = "asks"
            feed(f, s)
            same(f.currentPage, page, "f.currentPage")
            same(page.rowAt(0), phone, "page.rowAt(0)")
            same(page.rowAt(1), receiver, "page.rowAt(1)")
            verify(phone.expanded)
            compare(receiver.subtitle, "Mouse and keyboard, blocked")
            // a new device is inserted, an unplugged one moves sections, nothing is rebuilt
            const s2 = fx("d")
            s2.devices[0].connected = null
            s2.devices.push({key: "9999%00NEW", name: "New Keyboard", vendorId: "9999", serial: "NEW", icon: "keyboard",
                             builtin: false, connected: null, modes: [{ref: "9999:0001:x", label: "Keyboard", icon: "keyboard",
                             productId: "0001", decision: "always-allowed", ruleId: 50, inUse: false, canSetRule: false}],
                             deviceRule: null, customRules: []})
            feed(f, s2)
            compare(page.listView.count, 5)
            same(page.rowAt(0), receiver, "page.rowAt(0)")
            verify(phone.expanded)
            compare(phone.subtitle, "USB tethering always allowed, file transfer asks")
            compare(page.rowAt(page.listView.count - 1).title, "New Keyboard")
        }
        function test_activity_page() {
            const f = make(fx("d"))
            clickItem(findChild(child(f, "footer"), "footerAction"))
            settle(f)
            compare(f.pageName, "activity")
            const page = f.currentPage
            compare(child(f, "heading").text, "Recent activity")
            compare(page.listView.count, 1)
            compare(findChild(page.listView.itemAtIndex(0), "entryText").text, "Nimbus Phone switched to USB tethering, allowed by your rule")
            // it stays while snapshots come in
            feed(f, fx("d"))
            same(f.currentPage, page, "f.currentPage")
            clickItem(findChild(f.currentPage, "footerAction"))
            settle(f)
            compare(f.pageName, "list")
        }
        function test_f_empty_page() {
            const f = make(fx("f"))
            compare(f.pageName, "empty")
            compare(child(f, "heading").text, "No USB devices connected")
            const b = child(f, "builtinButton")
            compare(b.text, "Show built-in devices (2)")
            const page = f.currentPage
            compare(page.listView.count, 3)
            compare(page.rowAt(0).title, "Nimbus Phone")
            compare(page.rowAt(0).subtitle, "USB tethering always allowed, file transfer asks")
            builtinSpy.target = f
            builtinSpy.clear()
            clickItem(b)
            compare(builtinSpy.count, 1)
            compare(builtinSpy.signalArguments[0][0], true)
            compare(findChild(child(f, "footer"), "footerText").text, hhmm(1764064740) + "  Wireless Receiver was unplugged")
            // shown: the built-ins appear and the page becomes the list
            f.showBuiltin = true
            settle(f)
            compare(f.pageName, "list")
            same(f.currentPage, page, "f.currentPage")
            compare(page.listView.count, 5)
        }
        function test_g_usbguard_down() {
            const f = make(fx("g"))
            compare(f.pageName, "down")
            compare(child(f, "heading").text, "USBGuard isn’t running")
            compare(child(f, "body").text,
                    "New USB devices aren’t being checked, and nothing here can be changed until the service starts.")
            const start = child(f, "startButton")
            compare(start.text, "Start USBGuard")
            tryVerify(function () { return start.activeFocus })
            clickItem(start)
            compare(lastCall().method, "StartUsbGuard")
            compare(lastCall().signature, "")
            clickItem(child(f, "copyButton"))
            verify(clipboardText().indexOf("usbguard: down") === 0)
        }
        function test_no_service() {
            const f = make(null)
            compare(f.pageName, "no-service")
            compare(child(f, "heading").text, "USB Guard isn’t running")
            compare(child(f, "body").text,
                    "The USB Guard service isn’t available. Start it with: systemctl --user start usb-sentinel")
            verify(!child(f, "startButton").visible)
        }
        function test_show_all_devices_while_a_device_waits() {
            const f = make(fx("a"))
            clickItem(findChild(child(f, "footer"), "footerAction"))
            settle(f)
            compare(f.pageName, "list")
            const waiting = child(f, "waitingStatus")
            verify(waiting.visible)
            compare(waiting.text, "Nimbus Phone is waiting for your decision")
            compare(f.currentPage.rowAt(0).subtitle, "File transfer mode, waiting for you")
            verify(String(f.currentPage.rowAt(0).iconEmblem).indexOf("badge-waiting.svg") > 0)
            // snapshots don't pull it back to the question
            feed(f, fx("a"))
            compare(f.pageName, "list")
            clickItem(waiting)
            settle(f)
            compare(f.pageName, "question")
            // closing the popup brings the question back too
            clickItem(findChild(child(f, "footer"), "footerAction"))
            compare(f.pageName, "list")
            f.expanded = false
            settle(f)
            compare(f.pageName, "question")
        }

        // ---------------------------------------------------------------- narrow, long names, plain text
        function test_e_narrow_400() {
            const f = make(fx("e"), 400)
            verify(f.narrow)
            compare(f.pageName, "question")
            compare(findChild(child(f, "footer"), "footerAction").text, "Show all")
            verify(!findChild(child(f, "answer-0"), "keyHint").visible)
            verify(child(f, "heading").font.pointSize < Kirigami.Theme.defaultFont.pointSize * 1.4)
            // the list folds each row's default button into its expanded part
            const g = make(fx("d"), 400)
            const row = g.currentPage.rowAt(0)
            verify(!row.defaultActionButtonVisible)
            expandRow(g.currentPage, 0)
            const inner = findChild(row.customExpandedViewContentItem, "rowDefaultAction")
            verify(inner.visible)
            compare(inner.text, "Block now")
        }
        function test_long_name_does_not_widen_the_popup_data() {
            return [{tag: "question 650", fixture: "a", w: 650}, {tag: "question 400", fixture: "a", w: 400},
                    {tag: "list 650", fixture: "d", w: 650}, {tag: "list 400", fixture: "d", w: 400},
                    {tag: "outcome 650", fixture: "i", w: 650}, {tag: "danger 400", fixture: "c", w: 400}]
        }
        function test_long_name_does_not_widen_the_popup(data) {
            let long = ""
            while (long.length < 256)
                long += "Wide" + long.length
            long = long.slice(0, 256)
            compare(long.length, 256)
            const rename = function (s) {
                s.devices.forEach(function (d) { d.name = long })
                return s
            }
            const f = data.fixture === "i" ? make(rename(fx("a")), data.w) : make(rename(fx(data.fixture)), data.w)
            if (data.fixture === "i")
                feed(f, rename(fx("i")))
            if (f.pageName === "list")
                expandRow(f.currentPage, 0)
            if (child(f, "moreToggle") && child(f, "moreToggle").visible)
                clickItem(child(f, "moreToggle"))
            compare(f.width, data.w)
            compare(stackOf(f).width, data.w - 2 * Kirigami.Units.largeSpacing)
            const all = texts(f, []).filter(function (t) { return t.visible && t.text !== "" })
            verify(all.length > 5)
            let sawLong = false
            for (let i = 0; i < all.length; i++) {
                const t = all[i]
                const p = t.mapToItem(f, 0, 0)
                verify(p.x >= -0.5, t.objectName + " starts inside: " + p.x)
                verify(p.x + t.width <= f.width + 0.5, (t.objectName || t.text.slice(0, 30)) + " ends at " + (p.x + t.width))
                if (t.text.indexOf(long) >= 0) {
                    sawLong = true
                    verify(t.wrapMode !== Text.NoWrap || t.elide !== Text.ElideNone,
                           (t.objectName || "text") + " with the name must wrap or elide")
                }
            }
            verify(sawLong)
            if (child(f, "heading") && child(f, "heading").text.indexOf(long) >= 0)
                verify(child(f, "heading").lineCount > 1)
        }
        function test_device_text_is_plain_everywhere_data() {
            return [{tag: "a"}, {tag: "b2"}, {tag: "c"}, {tag: "caution"}, {tag: "d"}, {tag: "f"}, {tag: "b"},
                    {tag: "i"}, {tag: "k"}, {tag: "activity"}, {tag: "waiting list"}]
        }
        function test_device_text_is_plain_everywhere(data) {
            let f
            if (data.tag === "b" || data.tag === "i") {
                f = make(marked("a"))
                feed(f, marked(data.tag))
            } else if (data.tag === "k") {
                f = make(marked("a"))
                clickItem(child(f, "answer-0"))
                tryCompare(f, "request", 3)
                feed(f, marked("k"))
            } else if (data.tag === "activity") {
                f = make(marked("d"))
                f.showActivity()
                settle(f)
            } else if (data.tag === "waiting list") {
                f = make(marked("a"))
                f.showList()
                settle(f)
            } else {
                f = make(marked(data.tag))
            }
            if (child(f, "moreToggle") && child(f, "moreToggle").visible)
                clickItem(child(f, "moreToggle"))
            if (f.pageName === "list" || f.pageName === "empty") {
                for (let i = 0; i < f.currentPage.listView.count; i++)
                    expandRow(f.currentPage, i)
            }
            const all = texts(f, [])
            const withName = all.filter(function (t) { return t.text.indexOf("<b>Evil</b>") >= 0 })
            verify(withName.length > 0, "some text shows a device name")
            for (let i = 0; i < withName.length; i++)
                compare(withName[i].textFormat, Text.PlainText, (withName[i].objectName || "text") + ": " + withName[i].text)
        }

        // ---------------------------------------------------------------- tray icon, icons, motion
        // The header's button for the contextual action: Plasma's tray draws a
        // single action as a checkable icon button, so without an icon it was
        // an empty square
        // A device names itself: an "&" in its name is a character, never an
        // Alt shortcut (Qt takes "&x" in a button's text as one, and its
        // activation clicks the button)
        function test_ampersand_in_a_device_name_is_no_shortcut() {
            const s = fx("a")
            s.devices[0].name = "Nimbus &Phone"
            const f = make(s)
            clickItem(child(f, "moreToggle"))
            const every = child(f, "more-1")
            verify(every.visible)
            compare(every.title, "Always allow every mode of Nimbus &Phone…")
            compare(findChild(every, "answerTitle").text, "Always allow every mode of Nimbus &Phone…")
            compare(every.Accessible.name, "Always allow every mode of Nimbus &Phone…")
            keyClick(Qt.Key_P, Qt.AltModifier)
            wait(0)
            compare(fake.calls.length, 0)
            // the list page's waiting line, which opens the question
            clickItem(findChild(child(f, "footer"), "footerAction"))
            settle(f)
            compare(f.pageName, "list")
            const waiting = child(f, "waitingStatus")
            verify(waiting.visible)
            compare(findChild(waiting, "status").text, "Nimbus &Phone is waiting for your decision")
            compare(waiting.Accessible.name, "Nimbus &Phone is waiting for your decision")
            keyClick(Qt.Key_P, Qt.AltModifier)
            settle(f)
            compare(f.pageName, "list")
        }
        function test_builtin_action_has_an_icon_and_a_name() {
            const a = createTemporaryObject(builtinActionComp, root)
            compare(a.text, "Show built-in devices")
            verify(a.checkable)
            verify(a.icon.name !== "", "the action names an icon")
            // the icon resolves: a Kirigami.Icon of that name, with no fallback, draws it
            const bg = createTemporaryObject(panelComp, root, {color: "#202326", text: "#fcfcfc"})
            const ic = createTemporaryObject(iconComp, bg, {source: a.icon.name})
            tryVerify(function () { return ic.valid })
            wait(50)
            const img = grabImage(bg)
            let drawn = 0
            for (let x = 0; x < 22; x++) {
                for (let y = 0; y < 22; y++) {
                    if (!Qt.colorEqual(img.pixel(x, y), "#202326"))
                        drawn++
                }
            }
            verify(drawn > 30, "the icon draws: " + drawn + " pixels")
        }
        // the SVG text the compact icon shows (its source is a data URL)
        function drawnSvg(c) {
            const u = String(c.icon.source)
            const head = "data:image/svg+xml;utf8,"
            compare(u.slice(0, head.length), head)
            return decodeURIComponent(u.slice(head.length))
        }
        function test_compact_tray_icon() {
            const c = createTemporaryObject(compactComp, root, {trayIcon: "attention", width: 22, height: 22,
                                                                description: "Nimbus Phone is waiting for your decision"})
            // the package's glyph for the state, in the theme's text and neutral colours
            compare(drawnSvg(c), TrayIcon.svg("attention", "#fcfcfc", "#f67400"))
            compare(c.Accessible.name, "USB Guard")
            compare(c.Accessible.description, "Nimbus Phone is waiting for your decision")
            c.trayIcon = "active"
            compare(drawnSvg(c), TrayIcon.svg("active", "#fcfcfc", "#f67400"))
            c.trayIcon = "idle"
            compare(drawnSvg(c), TrayIcon.svg("idle", "#fcfcfc", "#f67400"))
            tryCompare(c.icon, "status", Image.Ready)
            // a standard icon size, centred
            compare(c.icon.width, 22)
            c.width = 26
            c.height = 26
            compare(c.icon.width, 22)
            compare(c.icon.x, 2)
            toggleSpy.target = c
            toggleSpy.clear()
            mouseClick(c)
            compare(toggleSpy.count, 1)
            compare(toggleSpy.signalArguments[0][0], true)
            c.expanded = true
            mouseClick(c)
            compare(toggleSpy.signalArguments[1][0], false)
        }
        // Hovered, the icon lights up as KDE draws a hovered icon (Kirigami.Icon's
        // `active`, KIconEffect::toActive): every colour channel gamma-lifted. The
        // three colours below were read off Kirigami.Icon { active: true } drawing
        // usbguard-attention.svg and -active.svg with the Plasma theme of
        // widget-shots (light and dark text colours).
        function test_compact_tray_icon_lights_up_on_hover() {
            compare(TrayIcon.hovered("#232629"), "#595d61")
            compare(TrayIcon.hovered("#fcfcfc"), "#fdfdfd")
            compare(TrayIcon.hovered("#f67400"), "#faa800")
            compare(TrayIcon.hovered(Qt.rgba(0, 0, 0, 1)), "#000000")
            compare(TrayIcon.hovered("#ffffff"), "#ffffff")
            const panel = createTemporaryObject(panelComp, root, {color: "#eff0f1", text: "#232629", width: 44, height: 44})
            const c = createTemporaryObject(compactComp, panel, {trayIcon: "attention", width: 44, height: 44})
            compare(drawnSvg(c), TrayIcon.svg("attention", "#232629", "#f67400"))
            mouseMove(c, 22, 22)
            tryVerify(function () { return c.containsMouse })
            compare(drawnSvg(c), TrayIcon.svg("attention", "#595d61", "#faa800"))
            // drawn so: a pixel inside the filled shield of the active glyph
            c.trayIcon = "active"
            tryCompare(c.icon, "status", Image.Ready)
            wait(50)
            const g = c.icon.mapToItem(panel, 0, 0, c.icon.width, c.icon.height)
            const unit = g.width / 22
            verify(Qt.colorEqual(grabImage(panel).pixel(Math.floor(g.x + 11 * unit), Math.floor(g.y + 4.5 * unit)), "#595d61"),
                   "the hovered shield is the lifted colour")
            // the pointer leaves: back to the panel's colours
            mouseMove(root, 600, 400)
            tryVerify(function () { return !c.containsMouse })
            compare(drawnSvg(c), TrayIcon.svg("active", "#232629", "#f67400"))
        }
        // the tray draws trayicon.js's text of the package files: the two must agree
        function test_tray_icon_files_are_the_drawn_glyphs() {
            ["idle", "active", "attention"].forEach(function (state) {
                const xhr = new XMLHttpRequest()
                xhr.open("GET", Qt.resolvedUrl("../contents/icons/usbguard-" + state + ".svg"), false)
                xhr.send()
                compare(xhr.responseText, TrayIcon.svg(state, TrayIcon.DEFAULT_TEXT, TrayIcon.DEFAULT_NEUTRAL), state)
                // every drawn element is symbolic, as Breeze's icons are
                const drawn = xhr.responseText.split("\n").filter(function (l) { return /^ *<(path|circle|rect) /.test(l) && !/fill="#/.test(l) && !/stroke="#/.test(l) })
                verify(drawn.length > 0, state)
                drawn.forEach(function (l) { verify(/class="ColorScheme-(Text|NeutralText)"/.test(l), state + ": " + l) })
            })
            // an unknown state draws the idle glyph; colours come as #rrggbb
            compare(TrayIcon.svg("other", "#000000", "#111111"), TrayIcon.svg("idle", Qt.rgba(0, 0, 0, 1), "#111111"))
            verify(TrayIcon.svg("attention", "#010203", Qt.rgba(1, 0.5, 0, 0.5)).indexOf("color:#ff8000;") > 0)
        }
        // WCAG relative luminance and contrast ratio of two colours
        function luminance(c) {
            const f = function (v) { return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4) }
            return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b)
        }
        function contrast(a, b) {
            const x = luminance(a), y = luminance(b)
            return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
        }
        function test_compact_icon_follows_the_panel_text_colour_data() {
            const sets = [{name: "dark", bg: "#202326", text: "#fcfcfc"}, {name: "light", bg: "#eff0f1", text: "#232629"}]
            const out = []
            sets.forEach(function (s) {
                ["idle", "active", "attention"].forEach(function (state) {
                    out.push({tag: s.name + " " + state, bg: s.bg, text: s.text, state: state})
                })
            })
            return out
        }
        function test_compact_icon_follows_the_panel_text_colour(data) {
            const panel = createTemporaryObject(panelComp, root, {color: data.bg, text: data.text, width: 48, height: 48})
            const c = createTemporaryObject(compactComp, panel, {trayIcon: data.state, width: 48, height: 48})
            verify(c !== null)
            // the SVG decodes asynchronously: on a loaded machine 100 ms is not always enough
            tryCompare(c.icon, "status", Image.Ready, 10000)
            wait(100)
            const img = grabImage(panel)
            // the glyph's 22-unit grid on the panel
            const g = c.icon.mapToItem(panel, 0, 0, c.icon.width, c.icon.height)
            const unit = g.width / 22
            const bx = g.x + 17 * unit, by = g.y + 16.6 * unit
            // every pixel the shield and trident changed, and those that stand out
            // from the panel by 3:1 (WCAG 1.4.11); the attention badge (centre 17, 16.6,
            // cut out at radius 5.2) keeps the scheme's neutral colour
            let ink = 0, strong = 0, best = 1
            for (let x = 0; x < 48; x++) {
                for (let y = 0; y < 48; y++) {
                    const p = img.pixel(x, y)
                    const inBadge = data.state === "attention" && Math.hypot(x + 0.5 - bx, y + 0.5 - by) < 5.2 * unit
                    if (Qt.colorEqual(p, data.bg) || inBadge)
                        continue
                    ink++
                    const r = contrast(p, Qt.color(data.bg))
                    best = Math.max(best, r)
                    if (r >= 3)
                        strong++
                }
            }
            const full = contrast(Qt.color(data.text), Qt.color(data.bg))
            verify(ink > 150, "the glyph is drawn: " + ink + " pixels")
            verify(strong >= ink / 2, strong + " of " + ink + " glyph pixels stand out 3:1 from the panel")
            verify(best >= full * 0.9, "the glyph reaches the text colour: " + best.toFixed(2) + " of " + full.toFixed(2))
            if (data.state === "attention") {
                const centre = img.pixel(Math.floor(bx), Math.floor(by))
                verify(Math.abs(centre.r - 0xf6 / 255) < 0.05 && Math.abs(centre.g - 0x74 / 255) < 0.05 && centre.b < 0.05,
                       "the badge is the neutral colour: " + centre)
            }
        }
        function test_icons_are_complete_and_symbolic() {
            const names = Glyphs.SYMBOLS.concat(["badge-waiting", "badge-allowed", "badge-blocked", "badge-danger",
                                                 "usbguard-idle", "usbguard-active", "usbguard-attention"])
            compare(Glyphs.SYMBOLS.length, 33)
            for (let i = 0; i < names.length; i++) {
                const xhr = new XMLHttpRequest()
                xhr.open("GET", Qt.resolvedUrl("../contents/icons/" + names[i] + ".svg"), false)
                xhr.send()
                const t = xhr.responseText
                verify(t.length > 0, names[i] + ".svg exists")
                verify(t.indexOf("<!-- SPDX-License-Identifier: GPL-2.0-or-later -->") > 0, names[i] + " SPDX")
                verify(t.indexOf("ColorScheme-Text") > 0 || t.indexOf("ColorScheme-Background") > 0, names[i] + " is symbolic")
            }
            // tokens from the snapshot map onto the set
            compare(Glyphs.file("storage"), "drive")
            compare(Glyphs.file("phone"), "phone")
            compare(Glyphs.file("switch"), "swap")
            compare(Glyphs.file("something new"), "plug")
        }
        function test_page_swaps_cross_fade_150_ms() {
            const f = make(fx("a"))
            compare(f.fadeDuration, Kirigami.Units.longDuration > 0 ? 150 : 0)
        }
        function test_motion_rules() {
            // nothing animates on keyboard moves in the list
            const g = make(fx("d"))
            compare(g.currentPage.listView.highlightMoveDuration, 0)
            // the mode-change message fades in when a question is rewritten (b2)
            const f = make(fx("a"))
            feed(f, fx("b2"))
            const note = child(f, "modeNote")
            verify(note.visible)
            tryCompare(note, "opacity", 1, 2000)
        }
        function test_badges_say_their_status() {
            const f = make(fx("c"))
            const badge = findChild(f.currentPage, "badge")
            verify(badge.visible)
            compare(badge.Accessible.name, "blocked")
            const g = make(fx("a"))
            compare(findChild(g.currentPage, "badge").Accessible.name, "waiting for you")
        }

        // ---------------------------------------------------------------- in-place updates
        // (the time they take is measured in tst_perf.qml, make widget-perf)
        function test_list_updates_in_place_100_devices() {
            const base = hundred()
            const f = make(base)
            compare(f.pageName, "list")
            const page = f.currentPage
            const list = page.listView
            compare(list.count, 100)
            const open = expandRow(page, 0)
            const keep = page.rowAt(1)
            const keepKey = keep.key
            // 20 snapshots, one device changed in each: its state, or one of its modes' decision
            const text = JSON.stringify(base)
            for (let k = 0; k < 20; k++) {
                const s = JSON.parse(text)
                const d = s.devices[(5 + 3 * k) % 100]
                if (k % 2 === 0 && d.connected)
                    d.connected.state = k % 4 === 0 ? "blocked" : "allowed"
                else
                    d.modes[1].decision = k % 4 === 1 ? "always-blocked" : "always-allowed"
                f.snapshot = s
                list.forceLayout()
            }
            same(page.rowAt(1), keep, "page.rowAt(1)")
            compare(keep.key, keepKey)
            same(page.rowAt(0), open, "page.rowAt(0)")
            verify(open.expanded)
            same(f.currentPage, page, "f.currentPage")
        }
    }
}
