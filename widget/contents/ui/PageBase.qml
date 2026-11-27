// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick

// What FullRepresentation needs from every page.
Item {
    // the FullRepresentation: data to render and the actions to call
    required property var full
    // full.actionsLocked while the page shows. Pages lock by dimming and by
    // taking the pointer, never by disabling each control: an enabled change
    // re-styles every themed part of a control, about 1 ms per Plasma button
    // (docs/performance.md, "Action lock"). A page waiting on the shelf
    // doesn't follow the lock at all.
    readonly property bool locked: visible && full.actionsLocked

    // give keyboard focus to the page's most likely control
    function focusPrimary() {
    }
    // forget what belonged to the previous question (More choices, the gate, scrolling)
    function reset() {
    }
    // after a failed action: focus its Try again
    function focusRetry() {
    }
}
