import QtQuick
import Quickshell
import Quickshell.Io
import qs.Ui

BarWidget {
    id: root
    moduleName: "io.github.mina-sayed.sahran"
    property string stateText: "offline"
    property string dashboardError: ""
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
                    const agents = (data.agents || []).join(", ") || "none";
                    const battery = data.has_battery ? data.battery + "%" : "n/a";
                    const temperature = data.temp_c > 0 ? data.temp_c + "°C" : "unknown";
                    root.statusTip = "Sahran: " + root.stateText + "\n" + (data.headline || "") +
                        "\nMode: " + (data.mode || "unknown") + "\nAgents: " + agents +
                        "\nCPU: " + temperature + " | Battery: " + battery +
                        "\nNetwork: " + (data.net && data.net.online ? "online" : "offline");
                } catch (_) {
                    root.stateText = "offline";
                    root.statusTip = "Sahran service unavailable";
                }
            }
        }
        stderr: StdioCollector {
            id: pollError
        }
        onExited: function(exitCode, exitStatus) {
            if (exitCode !== 0) {
                root.stateText = "offline";
                root.statusTip = pollError.text.trim() || "Sahran service unavailable";
            } else if (pollError.text.trim()) {
                root.statusTip += "\n" + pollError.text.trim();
            }
        }
    }
    Process {
        id: dashboard
        command: ["sahran", "ui"]
        stderr: StdioCollector {
            id: launchError
        }
        onExited: function(exitCode, exitStatus) {
            root.dashboardError = exitCode !== 0 ? (launchError.text.trim() || "Could not open the Sahran dashboard") : "";
        }
    }
    Process {
        id: toggle
        command: ["sahran", "toggle"]
        onExited: root.refresh()
    }
    WidgetButton {
        id: button
        anchors.fill: parent
        bar: root.bar
        active: root.stateText === "awake" || root.stateText === "cooling"
        dimmed: root.stateText === "offline"
        text: (root.vertical ? "" : "Sahran ") + (root.stateText === "awake" ? "●" :
              root.stateText === "cooling" ? "!" :
              root.stateText === "offline" ? "×" : "○")
        tooltipText: root.dashboardError || root.statusTip
        onPressed: function(buttonCode) {
            if (buttonCode === Qt.LeftButton && !dashboard.running)
                dashboard.running = true;
            else if (buttonCode === Qt.RightButton && !toggle.running)
                toggle.running = true;
        }
    }
}
