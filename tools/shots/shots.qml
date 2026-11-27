// SPDX-License-Identifier: GPL-2.0-or-later
// Renders every mockup state of the widget offscreen into build/shots/*.png,
// at 650 x 500 and 400 x 500 (the popup content under Plasma's tray header),
// for a visual check against docs/ui/final.png. Run: make widget-shots
// (README.md, Development). The fixtures are the ones the view tests use;
// states that are a sequence in real use (an answer, then its result) are
// replayed the same way here.
pragma ComponentBehavior: Bound
import QtQuick
import QtTest
import org.kde.kirigami as Kirigami
import "../../widget/contents/ui"
import "../../widget/contents/code/model.js" as Model

Item {
    id: root

    width: 650
    height: 500

    // Breeze Dark, set explicitly as well (the run command also points
    // XDG_CONFIG_HOME at tools/shots/kdeglobals so every colour set matches)
    Kirigami.Theme.inherit: false
    Kirigami.Theme.colorSet: Kirigami.Theme.Window
    Kirigami.Theme.backgroundColor: "#202326"
    Kirigami.Theme.textColor: "#fcfcfc"
    Kirigami.Theme.disabledTextColor: "#a1a9b1"
    Kirigami.Theme.highlightColor: "#3daee9"
    Kirigami.Theme.negativeTextColor: "#da4453"
    Kirigami.Theme.neutralTextColor: "#f67400"
    Kirigami.Theme.positiveTextColor: "#27ae60"

    // a fake service: request ids from 3, like the fixtures
    QtObject {
        id: fake
        property int nextRequest: 3
        function call(method, signature, args, onReply, onError) {
            const r = nextRequest
            nextRequest++
            if (onReply)
                Qt.callLater(function () { onReply(r) })
        }
    }

    Rectangle {
        id: stage
        width: root.width
        height: root.height
        color: Kirigami.Theme.backgroundColor
    }

    Component {
        id: fullComp
        FullRepresentation {}
    }
    Component {
        id: compactComp
        CompactRepresentation {}
    }

    TestCase {
        id: tc
        name: "shots"
        when: windowShown

        readonly property string out: String(Qt.resolvedUrl("../../build/shots/")).replace(/^file:\/\//, "")

        function raw(name) {
            const xhr = new XMLHttpRequest()
            xhr.open("GET", Qt.resolvedUrl("../../widget/tests/fixtures/" + name + ".json"), false)
            xhr.send()
            return xhr.responseText
        }
        function fx(name) {
            const r = Model.parse(raw(name))
            verify(r.ok, name)
            return r.s
        }
        function make(w) {
            fake.nextRequest = 3
            // the mockups show Always allow first: the "allow-mode" setting
            const f = createTemporaryObject(fullComp, stage, {backend: fake, expanded: true, width: w, height: 500,
                                                             defaultAnswer: "allow-mode"})
            verify(f !== null)
            f.promptGuard = 0    // the replays press answers at once
            return f
        }
        function settle(f) {
            tryVerify(function () { return f.currentPage !== null && !findChild(f, "stack").busy }, 3000)
            wait(Kirigami.Units.longDuration + 50)
        }
        function feed(f, name) {
            f.snapshot = fx(name)
            settle(f)
        }
        function save(f, name) {
            wait(60)
            // the window's content item, so open menus (an overlay) are in the picture
            grabImage(root.Window.contentItem).save(out + name + "-" + f.width + ".png")
        }
        function pressPrimary(f) {
            const a0 = findChild(f.currentPage, "answer-0")
            mouseClick(a0)
            tryCompare(f, "request", 3)
        }
        function expandFirstRow(f) {
            const page = f.currentPage
            page.listView.currentIndex = 0
            const row = page.rowAt(0)
            row.expand()
            tryVerify(function () { return row.customExpandedViewContentItem !== null }, 2000)
            wait(Kirigami.Units.longDuration * 2)
            return row
        }

        // one state at both widths; build(f) brings the popup into that state
        function render(name, build) {
            for (const w of [650, 400]) {
                root.width = w
                const f = make(w)
                build(f)
                save(f, name)
                f.destroy()
                wait(0)
            }
            root.width = 650
        }

        function test_states() {
            render("a", function (f) { feed(f, "a") })
            render("b", function (f) { feed(f, "a"); feed(f, "b") })
            render("b2", function (f) { feed(f, "a"); feed(f, "b2") })
            render("c", function (f) { feed(f, "c") })
            render("caution", function (f) { feed(f, "caution") })
            render("d", function (f) {
                feed(f, "d")
                const row = expandFirstRow(f)
                if (f.width >= 650) {
                    const table = findChild(row.customExpandedViewContentItem, "modeTable")
                    mouseClick(table.menuButton(1))
                    tryVerify(function () { return table.menuAt(1).opened }, 2000)
                }
            })
            render("e", function (f) { feed(f, "e") })
            render("e2", function (f) {
                feed(f, "e2")
                mouseClick(findChild(f.currentPage, "moreToggle"))
                wait(Kirigami.Units.longDuration)
            })
            render("f", function (f) { feed(f, "f") })
            render("g", function (f) { feed(f, "g") })
            render("h", function (f) { feed(f, "a"); pressPrimary(f); wait(200); feed(f, "h") })
            render("i", function (f) { feed(f, "a"); feed(f, "i") })
            render("j", function (f) { feed(f, "a"); pressPrimary(f); feed(f, "j") })
            render("k", function (f) { feed(f, "a"); pressPrimary(f); feed(f, "k") })
            render("activity", function (f) { feed(f, "d"); f.showActivity(); settle(f) })
            render("waiting-list", function (f) { feed(f, "a"); f.showList(); settle(f) })
            render("no-service", function (f) { f.snapshot = null; settle(f) })
        }

        function test_tray() {
            // the three tray icons at panel size (22 px) and at 4x, on the window colour
            root.width = 3 * 120
            root.height = 120
            const states = ["idle", "active", "attention"]
            const made = []
            for (let i = 0; i < 3; i++) {
                made.push(createTemporaryObject(compactComp, stage, {trayIcon: states[i], x: i * 120 + 10, y: 10, width: 22, height: 22}))
                made.push(createTemporaryObject(compactComp, stage, {trayIcon: states[i], x: i * 120 + 10, y: 26, width: 88, height: 88}))
            }
            wait(100)
            grabImage(stage).save(out + "tray.png")
            root.width = 650
            root.height = 500
        }
    }
}
