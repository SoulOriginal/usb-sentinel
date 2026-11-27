// SPDX-License-Identifier: GPL-2.0-or-later
// Run: make widget-test (one file by hand: README.md, Development; never on a real session bus)
// The dev preview (tools/preview/preview.qml) must show the popup for every
// fixture, at a real size and with something drawn, and its fake service must
// play success, a cancelled password and a failure.
import QtQuick
import QtTest

Item {
    TestCase {
        id: tc
        name: "preview"
        when: windowShown

        property var win: null

        function initTestCase() {
            const c = Qt.createComponent(Qt.resolvedUrl("../../tools/preview/preview.qml"))
            verify(c.status === Component.Ready, c.errorString())
            win = c.createObject(null)
            verify(win !== null)
        }
        function cleanupTestCase() {
            win.destroy()
        }
        function settle() {
            tryVerify(function () {
                return win.popup !== null && win.popup.currentPage !== null && !findChild(win.popup, "stack").busy
            }, 3000)
            wait(300)
        }
        // how many sampled pixels differ from the top-left one: a blank area has none
        function drawn(item) {
            const img = grabImage(item)
            const ref = img.pixel(2, 2)
            let n = 0
            for (let x = 0; x < item.width; x += 4) {
                for (let y = 0; y < item.height; y += 4) {
                    if (!Qt.colorEqual(img.pixel(x, y), ref))
                        n++
                }
            }
            return n
        }
        function load(name) {
            win.load(name)
            settle()
            win.popup.promptGuard = 0
        }

        function test_every_fixture_shows_the_popup_data() {
            return ["a", "b", "b2", "c", "caution", "d", "e", "e2", "f", "g", "h", "i", "j", "k", "no service"]
                .map(function (n) { return {tag: n, name: n} })
        }
        function test_every_fixture_shows_the_popup(data) {
            load(data.name)
            const p = win.popup
            verify(p.visible)
            verify(p.width >= 650, "popup width " + p.width)
            verify(p.height >= 400, "popup height " + p.height)
            const page = p.currentPage
            verify(page.visible && page.opacity === 1)
            verify(page.width > 600 && page.height > 350, "page " + page.width + " x " + page.height)
            const n = drawn(p)
            verify(n > 200, "the popup shows content: " + n + " sampled pixels differ")
        }
        function test_narrow_popup() {
            win.narrow = true
            load("a")
            compare(win.popup.width, 400)
            verify(drawn(win.popup) > 200)
            win.narrow = false
        }
        function test_fake_service_success_cancel_and_failure() {
            load("a")
            const n0 = win.logCount
            findChild(win.popup.currentPage, "answer-0").clicked()
            verify(win.logCount > n0)
            tryVerify(function () { return findChild(win.popup.currentPage, "answer-0").busy }, 1000)
            tryVerify(function () { return win.popup.pageName === "outcome" }, 3000)
            settle()
            compare(findChild(win.popup.currentPage, "heading").text, "Nimbus Phone is connected for file transfer")

            win.cancelPassword = true
            load("a")
            findChild(win.popup.currentPage, "answer-0").clicked()
            tryVerify(function () { return findChild(win.popup.currentPage, "resultNote").visible }, 3000)
            compare(findChild(win.popup.currentPage, "resultNote").text, "Password dialog closed. Nothing was changed.")
            win.cancelPassword = false

            win.failNext = true
            load("d")
            win.popup.currentPage.rowAt(2).defaultAction.trigger()
            tryVerify(function () { return findChild(win.popup.currentPage, "actionNote").kind === "error" }, 3000)
            compare(findChild(win.popup.currentPage, "actionNote").text, "Couldn’t change the rules. Gaming Mouse is as it was.")
            win.failNext = false
        }
    }
}
