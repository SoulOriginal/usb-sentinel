// SPDX-License-Identifier: GPL-2.0-or-later
import QtQuick
import org.kde.plasma.configuration

// The widget's settings pages (Configure USB Guard…).
ConfigModel {
    ConfigCategory {
        name: "General"
        icon: "configure"
        source: "ConfigGeneral.qml"
    }
}
