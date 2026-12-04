import QtQuick
import Quickshell
import Quickshell.Io
import qs.Ui
import qs.Commons as Commons

BarWidget {
    id: root
    moduleName: "io.github.mina-sayed.sahran"
    property string stateText: "offline"
    property string statusTip: "Sahran service unavailable"
    implicitWidth: button.implicitWidth
    implicitHeight: button.implicitHeight

    function refresh() {
        if (!poll.running)
            poll.running = true
    }
    Component.onCompleted: refresh()

    Timer {
        interval: 5000
        repeat: true
        running: true
        onTriggered: root.refresh()
    }
    Process {
        id: poll
        command: ["sahran", "status", "-j"]
        stdout: StdioCollector {
            onStreamFinished: {
                try {
                    const data = JSON.parse(text);
                    root.stateText = data.state === "awake" && !data.inhibiting ? "watching" : data.state;
                    root.statusTip = "Sahran: " + root.stateText + "\n" + (data.headline || "");
                } catch (_) {
                    root.stateText = "offline";
                    root.statusTip = "Sahran service unavailable";
                }
            }
        }
        onExited: function(exitCode, exitStatus) {
            if (exitCode !== 0) {
                root.stateText = "offline";
                root.statusTip = "Sahran service unavailable";
            }
        }
    }
    Process {
        id: dashboard
        command: ["sahran", "ui"]
    }
    WidgetButton {
        id: button
        anchors.fill: parent
        bar: root.bar
        text: root.stateText === "awake" ? "Sahran ●" :
              root.stateText === "cooling" ? "Sahran !" :
              root.stateText === "offline" ? "Sahran ×" : "Sahran ○"
        tooltipText: root.statusTip
        onPressed: function(buttonCode) {
            if (buttonCode === Qt.LeftButton && !dashboard.running)
                dashboard.running = true;
        }
    }
}
