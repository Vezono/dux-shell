pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services

// Front end for the user's `ovpn-sec` script: .ovpn files whose credentials live in the
// Secret Service under (ovpn-file <basename>, field username|password) and which run as a
// root `openvpn` process. The tunnel is started detached so it survives shell restarts.
Singleton {
    id: root
    readonly property var log: Log.scoped("OvpnSecService")

    readonly property int pollIntervalMs: 3000
    readonly property int startGraceMs: 6000
    readonly property int leaveTimeoutMs: 15000
    readonly property string directory: Paths.expandTilde(SettingsData.ovpnSecDirectory)

    property bool scriptAvailable: false
    property bool scanning: false
    property var files: []
    property var running: ({})
    property var connected: ({})
    property var pending: ({})
    property var leaving: ({})
    // Polling only bridges a connect or disconnect; idle state is refreshed on demand.
    readonly property bool transitioning: Object.keys(pending).length > 0 || Object.keys(leaving).length > 0

    signal credentialsRequested(string name)

    function refresh() {
        if (scriptAvailable)
            scan();
        else
            probe();
    }

    readonly property var connectedNames: Object.keys(connected)

    function disconnectAll() {
        for (const name of Object.keys(running))
            disconnect(name);
    }

    function stateOf(name) {
        if (connected[name])
            return "connected";
        if (running[name] || pending[name])
            return "connecting";
        return "idle";
    }

    function pathOf(name) {
        return directory + "/" + name;
    }

    function logPath(name) {
        return Quickshell.env("XDG_RUNTIME_DIR") + "/dms-ovpn-" + name + ".log";
    }

    function probe() {
        Proc.runCommand("ovpn-sec.probe", ["sh", "-c", "command -v ovpn-sec secret-tool openvpn | wc -l"], output => {
            scriptAvailable = parseInt(output) === 3;
            if (scriptAvailable)
                scan();
        }, 0);
    }

    function scan() {
        if (!scriptAvailable || scanning)
            return;
        scanning = true;
        const script = 'for f in "$1"/*.ovpn; do [ -f "$f" ] && echo "F ${f##*/}"; done\n' + 'pgrep -af "^openvpn --config " | while read -r pid rest; do echo "R $rest"; done\n' + 'for l in "$XDG_RUNTIME_DIR"/dms-ovpn-*.log; do [ -f "$l" ] && grep -q "Initialization Sequence Completed" "$l" && echo "C ${l##*/dms-ovpn-}"; done\n' + 'true';
        Proc.runCommand("ovpn-sec.scan", ["sh", "-c", script, "sh", directory], output => {
            scanning = false;
            applyScan(output);
        }, 0);
    }

    function applyScan(output) {
        const names = [];
        const nowRunning = {};
        const connectedLogs = {};
        for (const line of output.split("\n")) {
            const body = line.slice(2);
            switch (line.charAt(0)) {
            case "F":
                names.push(body);
                break;
            case "R":
                {
                    const m = body.match(/^openvpn --config (.+?) --auth-user-pass /);
                    if (m)
                        nowRunning[m[1].slice(m[1].lastIndexOf("/") + 1)] = true;
                    break;
                }
            case "C":
                connectedLogs[body.replace(/\.log$/, "")] = true;
                break;
            }
        }

        // A finished run leaves its log behind, so a log only counts while openvpn is alive.
        const nowConnected = {};
        for (const name in nowRunning) {
            if (connectedLogs[name])
                nowConnected[name] = true;
        }

        const nextPending = {};
        for (const name in pending) {
            if (nowRunning[name]) {
                if (!nowConnected[name])
                    nextPending[name] = pending[name];
                continue;
            }
            if (Date.now() - pending[name] < startGraceMs) {
                nextPending[name] = pending[name];
                continue;
            }
            reportFailure(name);
        }

        files = names.sort((a, b) => a.localeCompare(b)).map(n => ({
                    name: n,
                    path: pathOf(n)
                }));
        const nextLeaving = {};
        for (const name in leaving) {
            if (nowRunning[name] && Date.now() - leaving[name] < leaveTimeoutMs)
                nextLeaving[name] = leaving[name];
        }
        leaving = nextLeaving;
        running = nowRunning;
        connected = nowConnected;
        pending = nextPending;
    }

    function reportFailure(name) {
        Proc.runCommand(null, ["tail", "-n", "3", logPath(name)], output => {
            ToastService.showError(I18n.tr("Connection failed"), name + "\n" + output.trim());
        }, 0);
    }

    function setPending(name, on) {
        const next = Object.assign({}, pending);
        if (on)
            next[name] = Date.now();
        else
            delete next[name];
        pending = next;
    }

    function connect(name) {
        if (stateOf(name) !== "idle")
            return;
        Proc.runCommand(null, ["secret-tool", "lookup", "ovpn-file", name, "field", "username"], (output, exitCode) => {
            if (exitCode !== 0 || output.trim() === "") {
                credentialsRequested(name);
                return;
            }
            launch(name);
        }, 0);
    }

    function launch(name) {
        setPending(name, true);
        Quickshell.execDetached(["setsid", "-f", "sh", "-c", 'exec ovpn-sec connect "$1" >"$2" 2>&1', "sh", pathOf(name), logPath(name)]);
    }

    function disconnect(name) {
        const pattern = "^openvpn --config " + pathOf(name).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + " ";
        // pkill exits 1 when nothing matched, so a sudo failure needs its own code.
        const script = 'sudo -n true 2>/dev/null || exit 3; sudo -n pkill -TERM -f -- "$1"; exit 0';
        Proc.runCommand(null, ["sh", "-c", script, "sh", pattern], (output, exitCode) => {
            if (exitCode !== 0)
                ToastService.showError(I18n.tr("Failed to disconnect"), I18n.tr("Could not stop openvpn; passwordless sudo is required"));
            setPending(name, false);
            const next = Object.assign({}, leaving);
            next[name] = Date.now();
            leaving = next;
            scan();
        }, 0);
    }

    function storeCredentials(name, username, password, thenConnect) {
        secretWriter.queue = [
            {
                field: "username",
                value: username
            },
            {
                field: "password",
                value: password
            }
        ];
        secretWriter.fileName = name;
        secretWriter.thenConnect = thenConnect;
        secretWriter.next();
    }

    Process {
        id: secretWriter

        property var queue: []
        property string fileName: ""
        property bool thenConnect: false
        property string pendingValue: ""

        function next() {
            if (queue.length === 0) {
                if (thenConnect)
                    root.launch(fileName);
                return;
            }
            const item = queue[0];
            queue = queue.slice(1);
            pendingValue = item.value;
            command = ["secret-tool", "store", "--label=OpenVPN " + item.field + " for " + fileName, "ovpn-file", fileName, "field", item.field];
            stdinEnabled = true;
            running = true;
        }

        onStarted: {
            write(pendingValue);
            pendingValue = "";
            stdinEnabled = false;
        }
        onExited: code => {
            if (code !== 0) {
                queue = [];
                ToastService.showError(I18n.tr("Failed to save VPN credentials"));
                return;
            }
            next();
        }
    }

    Timer {
        id: pollTimer
        interval: root.pollIntervalMs
        running: root.transitioning
        repeat: true
        triggeredOnStart: true
        onTriggered: root.scan()
    }
}
