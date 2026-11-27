// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick

// Copies plain text to the clipboard through a hidden TextEdit (QML has no
// clipboard API). Used for "Copy error details", "Copy rule text" and
// "Show details"; nothing here is ever shown.
Item {
    function copy(text: string) {
        buffer.text = text
        buffer.selectAll()
        buffer.copy()
        buffer.text = ""
    }

    visible: false
    width: 0
    height: 0

    TextEdit {
        id: buffer
        textFormat: TextEdit.PlainText
    }
}
