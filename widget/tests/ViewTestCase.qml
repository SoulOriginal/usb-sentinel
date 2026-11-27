// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import QtTest
import org.kde.kirigami as Kirigami
import "../contents/code/model.js" as Model

// The TestCase of tst_views.qml and tst_perf.qml: fixtures, a
// FullRepresentation with the fake backend, and waiting until it settles.
TestCase {
    // FullRepresentation's component, the item it is made in, the fake service
    required property Component fullComponent
    required property Item host
    required property FakeBackend backend

    when: windowShown

    function raw(name) {
        const xhr = new XMLHttpRequest()
        xhr.open("GET", Qt.resolvedUrl("fixtures/" + name + ".json"), false)
        xhr.send()
        return xhr.responseText
    }
    function fx(name) {
        const r = Model.parse(raw(name))
        verify(r.ok, "fixture " + name + ": " + r.error)
        return r.s
    }
    // answer: the default answer setting; the mockups (and so most tests) show
    // Always allow first, the "allow-mode" setting
    function make(snapshot, w, answer) {
        backend.reset()
        const f = createTemporaryObject(fullComponent, host, {backend: backend, expanded: true,
                                                              width: w === undefined ? 650 : w, height: 500,
                                                              defaultAnswer: answer === undefined ? "allow-mode" : answer})
        verify(f !== null)
        // most tests press answers at once; the guard has its own test
        f.promptGuard = 0
        // assigned, not passed as an initial property: initial properties go
        // through a QVariantMap and arrays stop being arrays (main.qml binds it)
        f.snapshot = snapshot
        settle(f)
        return f
    }
    function stackOf(f) {
        return findChild(f, "stack")
    }
    function settle(f) {
        tryVerify(function () { return f.currentPage !== null && !stackOf(f).busy }, 2000)
        wait(0)
        // a reused page shown just now lays its list out on the next polish
        const view = f.currentPage.listView
        if (view) {
            tryVerify(function () { return view.height > 0 }, 2000)
            view.forceLayout()
        }
    }
    function feed(f, snapshot) {
        f.snapshot = snapshot
        settle(f)
    }
    // object identity (compare() would walk two different items property by property)
    function same(a, b, what) {
        if (a === b)
            return
        // an object destroyed meanwhile (a rebuilt delegate) can't be printed
        const show = function (o) {
            try {
                return String(o)
            } catch (e) {
                return "a destroyed object"
            }
        }
        verify(false, what + ": expected the same object, got " + show(a) + " and " + show(b))
    }
    function median(list) {
        const l = list.slice().sort(function (x, y) { return x - y })
        return l[Math.floor(l.length / 2)]
    }
    // fixture d with 100 devices, a third of them not connected
    function hundred() {
        const s = fx("d")
        const tpl = s.devices[0]
        const devs = []
        for (let i = 0; i < 100; i++) {
            const d = JSON.parse(JSON.stringify(tpl))
            d.key = "1a2b%00SER" + i
            d.name = "Device " + i
            d.serial = "SER" + i
            d.connected.id = 100 + i
            if (i % 3 === 0)
                d.connected = null
            devs.push(d)
        }
        s.devices = devs
        return s
    }
    function expandRow(page, i) {
        const r = page.rowAt(i)
        verify(r !== null, "row " + i)
        r.expand()
        tryVerify(function () { return r.customExpandedViewContentItem !== null }, 2000)
        // let Kirigami's height animation finish before anything is clicked
        tryVerify(function () { return r.height >= r.implicitHeight && r.customExpandedViewContentItem.height > 0 }, 2000)
        wait(Kirigami.Units.longDuration)
        return r
    }
}
