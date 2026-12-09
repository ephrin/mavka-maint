import AppKit
import SwiftUI
import UserNotifications
import ServiceManagement

let appID = "local.mavka-maint.alerts"
let appTitle = "mavka-maint"
let defaultLogPath = NSHomeDirectory() + "/Library/Group Containers/2BUA8C4S2C.com.1password/Library/Application Support/1Password/Data/logs"

enum AlertLevel: String, Codable, CaseIterable, Identifiable {
    case info, warning, critical
    var id: String { rawValue }
    var title: String { rawValue.capitalized }
    var rank: Int { Self.allCases.firstIndex(of: self)! }
    var color: Color { switch self { case .info: return .teal; case .warning: return .orange; case .critical: return .red } }
    var symbol: String { switch self { case .info: return "info.circle.fill"; case .warning: return "exclamationmark.triangle.fill"; case .critical: return "exclamationmark.octagon.fill" } }
}
struct AlertRule: Codable, Identifiable, Equatable {
    var id = UUID().uuidString
    var name = "New rule"
    var pattern = ""
    var mode = "contains"
    var level: AlertLevel = .info
    var enabled = true
    var caseSensitive = false
    static var starters: [AlertRule] { [
        AlertRule(name: "CLI request or authorization mention", pattern: "\\b(cli|authorization)\\b", mode: "regex", level: .info),
        AlertRule(name: "Denied or error", pattern: "denied|error", mode: "regex", level: .warning),
        AlertRule(name: "Export mentioned", pattern: "export", level: .critical)
    ] }
}
struct AppSettings: Codable {
    var processPreview: Bool? = nil
    var includeBrowserHelper: Bool? = nil
    var folder = ""
    var bookmark: Data? = nil
    var rules = AlertRule.starters
    var cooldown = 30
    var notifications = true
    var minimumLevel: AlertLevel = .info
    var sound = true
    var resumeOnLaunch = false
}
struct BackendConfig: Encodable {
    var scope: String
    var rules: [AlertRule]
    var cooldown: Int
    var sample = ""
    var includeBrowserHelper = false
}
struct BackendEvent: Decodable {
    var kind: String
    var time: String
    var ruleID: String?
    var level: AlertLevel?
    var count: Int?
    var files: Int?
    var message: String?
    var evidence: LogEvidence?
}
struct Activity: Codable, Identifiable {
    var id = UUID()
    var date = Date()
    var title: String
    var level: AlertLevel
    var count: Int
    var detail: String
    var source = "Selected log folder"
    var kind = "match"
    var evidence: LogEvidence? = nil
    var notification: String? = nil
}
struct EventHistory: Decodable {
    var version: Int
    var events: [Activity]
}

@MainActor final class AlertStore: NSObject, ObservableObject, UNUserNotificationCenterDelegate {
    @Published var settings = AppSettings()
    @Published var selection = "Events"
    @Published var phase = "Paused"
    @Published var detail = "Choose a log folder to get started."
    @Published var errorMessage: String?
    @Published var notificationStatus = "Checking…"
    @Published var notificationFeedback = ""
    @Published var activity: [Activity] = []
    @Published var historyError: String?
    @Published var historyLoaded = false
    @Published var historyBusy = false
    private let historyQueue = DispatchQueue(label:"local.mavka-maint.history",qos:.utility)
    private var historyPending = 0
    var pendingHistoryWrites: Bool { historyPending > 0 }
    var sourceName: String { demo ? "Demo logs" : settings.folder == defaultLogPath ? "1Password logs" : "Selected log folder" }
    @Published var files = 0
    @Published var lastCheck: Date?
    @Published var loginEnabled = false
    @Published var loginNeedsApproval = false
    @Published var testResult = ""
    @Published var testing = false
    @Published var totalMatches = 0
    @Published var rulesRevision = ""
    @Published var rulesReady = false
    @Published var rulesBusy = false
    @Published var rulesFileStatus = "Loading rules file…"
    @Published var rulesFileError: String?
    var rulesPath: String { (rulesDirectory as NSString).appendingPathComponent("rules.json") }
    private var rulesDirectory = ""
    private var acceptedRules: RulesDocument?
    private var rulesTimer: Timer?
    private var previewTimer: Timer?
    private var previewBusy = false
    @Published var previews: [OPPreview] = []
    @Published var previewStatus = ""
    private var rulesReading = false
    private var rulesGeneration = UUID()
    private var rulesClosing = false
    private var monitoringRequested = false
    let demo: Bool
    var statusChanged: (() -> Void)?
    var running: Bool { process != nil }
    var activeRules: Int { settings.rules.filter(\.enabled).count }
    var notificationsAllowed = false
    private var process: Process?
    private var control: FileHandle?
    private var outputPipe: Pipe?
    private var errorPipe: Pipe?
    private var stream = Data()
    private var stderr = Data()
    private var generation = UUID()
    private var receivedCompletion = false
    private var scopedURL: URL?
    private let stateURL: URL
    private var demoRoot: URL?
    private var demoGeneration = UUID()

    init(demo: Bool) {
        self.demo = demo
        if demo {
            let root = FileManager.default.temporaryDirectory.resolvingSymlinksInPath().appendingPathComponent("mavka-maint-demo-" + UUID().uuidString)
            demoRoot = root
            stateURL = root.appendingPathComponent("settings.json")
        } else {
            stateURL = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("mavka-maint/settings.json")
        }
        super.init()
        if demo, let root = demoRoot {
            do {
                let logs = root.appendingPathComponent("logs")
                try FileManager.default.createDirectory(at: logs, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
                try Data("Synthetic history, ignored on startup.\n".utf8).write(to: logs.appendingPathComponent("example.log"))
                if let canonical = realpath(logs.path, nil) {
                    settings.folder = String(cString:canonical)
                    free(canonical)
                } else { throw CocoaError(.fileReadNoPermission) }
                detail = "Demo uses temporary synthetic logs only."
            } catch { errorMessage = "Could not create the temporary demo." }
        } else {
            do {
                if FileManager.default.fileExists(atPath: stateURL.path) {
                    guard try stateURL.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink != true,
                          try stateURL.deletingLastPathComponent().resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink != true else { throw CocoaError(.fileReadNoPermission) }
                    let attributes = try FileManager.default.attributesOfItem(atPath: stateURL.path)
                    guard (attributes[.size] as? NSNumber)?.intValue ?? Int.max <= 128 * 1024 else { throw CocoaError(.fileReadTooLarge) }
                    let data = try Data(contentsOf: stateURL)
                    guard data.count <= 128 * 1024 else { throw CocoaError(.fileReadTooLarge) }
                    settings = try JSONDecoder().decode(AppSettings.self, from: data)
                    detail = settings.folder.isEmpty ? "Choose a log folder to get started." : "Ready to monitor new log lines."
                }
            } catch { errorMessage = "Saved settings could not be read. They have not been overwritten." }
        }
        if !demo && !FileManager.default.fileExists(atPath: stateURL.path) { save() }
        UNUserNotificationCenter.current().delegate = self
        refreshNotifications()
        refreshLogin()
        rulesDirectory = demo ? URL(fileURLWithPath:settings.folder).deletingLastPathComponent().path : stateURL.deletingLastPathComponent().path
        loadHistory()
        reloadRulesFile(initial:true)
        previewTimer = Timer.scheduledTimer(withTimeInterval:1,repeats:true) { [weak self] _ in DispatchQueue.main.async { self?.refreshPreview() } }
        rulesTimer = Timer.scheduledTimer(withTimeInterval:2,repeats:true) { [weak self] _ in
            DispatchQueue.main.async { self?.reloadRulesFile() }
        }
    }
    func save() {
        guard !demo else { return }
        do {
            let directory = stateURL.deletingLastPathComponent()
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
            guard try directory.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink != true else { throw CocoaError(.fileWriteNoPermission) }
            if FileManager.default.fileExists(atPath: stateURL.path), try stateURL.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink == true { throw CocoaError(.fileWriteNoPermission) }
            try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: directory.path)
            try JSONEncoder().encode(settings).write(to: stateURL, options: .atomic)
            try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: stateURL.path)
        } catch { errorMessage = "Could not save private settings: " + error.localizedDescription }
    }
    func reloadRulesFile(initial: Bool = false) {
        guard !rulesClosing && !rulesBusy && !rulesReading else { return }
        rulesReading = true
        let token = rulesGeneration
        let args = initial ? ["init","--stdin","--json"] : ["read"]
        runRulesFileCommand(args,document:initial ? RulesDocument(settings:settings) : nil,isolatedDirectory:demo ? rulesDirectory : nil) { [weak self] result in
            guard let self, !self.rulesClosing, self.rulesGeneration == token else { return }
            self.rulesReading = false
            switch result {
            case .success(let state): self.acceptRulesFile(state)
            case .failure(let error):
                self.rulesFileStatus = self.rulesReady ? "Invalid or unavailable file; keeping the last valid rules." : "Waiting for a valid rules file."
                self.rulesFileError = error.localizedDescription
            }
        }
    }
    private func acceptRulesFile(_ state: RulesFileState) {
        if rulesReady && rulesRevision == state.revision && rulesFileError == nil { return }
        let changed = acceptedRules != state.config
        let needsRestart = settings.rules != state.config.rules || settings.cooldown != state.config.cooldownSeconds || (settings.includeBrowserHelper ?? false) != state.config.includeBrowserHelper
        acceptedRules = state.config
        state.config.merge(into:&settings)
        rulesRevision = state.revision; rulesReady = true; rulesFileError = nil
        rulesFileStatus = "Loaded from file · checks for changes every 2 seconds"
        if changed { save() }
        if needsRestart && running {
            let requested = monitoringRequested
            stop(); monitoringRequested = requested
        }
        if monitoringRequested && !running && activeRules > 0 { start() }
        if monitoringRequested && activeRules == 0 { detail = "All matching rules are disabled. Monitoring resumes when a rule is enabled." }
        statusChanged?()
    }
    private func publishRules(_ document: RulesDocument, completion: (() -> Void)? = nil) {
        guard rulesReady && !rulesBusy else { errorMessage = "Wait for a valid rules file before saving."; return }
        rulesBusy = true; rulesGeneration = UUID(); rulesReading = false
        let revision = rulesRevision
        runRulesFileCommand(["apply","--stdin","--json","--expect-revision",revision],document:document,isolatedDirectory:demo ? rulesDirectory : nil) { [weak self] result in
            guard let self, !self.rulesClosing else { return }
            self.rulesBusy = false
            switch result {
            case .success(let state): self.errorMessage = nil; self.acceptRulesFile(state); completion?()
            case .failure(let error): self.errorMessage = error.localizedDescription; self.reloadRulesFile()
            }
        }
    }
    func changedSettings(localOnly: Bool = false) {
        if localOnly { save(); return }
        let candidate = RulesDocument(settings:settings)
        // Continue using the accepted configuration until the file write succeeds.
        acceptedRules?.merge(into:&settings)
        publishRules(candidate)
    }
    func chooseFolder() {
        let panel = NSOpenPanel()
        panel.title = "Choose the diagnostic logs folder"
        panel.message = "Only new .log lines in this folder will be matched. Choose logs, not a vault or credential store."
        panel.canChooseDirectories = true; panel.canChooseFiles = false; panel.allowsMultipleSelection = false
        panel.prompt = "Use this folder"
        panel.directoryURL = URL(fileURLWithPath: settings.folder.isEmpty ? defaultLogPath : settings.folder)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        stop()
        settings.folder = url.path
        settings.bookmark = try? url.bookmarkData(options: [.withSecurityScope], includingResourceValuesForKeys: nil, relativeTo: nil)
        detail = "Folder selected. Start monitoring when you’re ready."
        save()
    }
    func refreshNotifications() {
        UNUserNotificationCenter.current().getNotificationSettings { value in
            DispatchQueue.main.async {
                self.notificationsAllowed = value.authorizationStatus == .authorized || value.authorizationStatus == .provisional
                switch value.authorizationStatus {
                case .authorized, .provisional: self.notificationStatus = "Allowed"
                case .denied: self.notificationStatus = "Off in macOS"
                case .notDetermined: self.notificationStatus = "Not enabled"
                default: self.notificationStatus = "Unavailable"
                }
            }
        }
    }
    func requestNotifications() {
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) { _, error in
            DispatchQueue.main.async {
                if let error { self.errorMessage = error.localizedDescription }
                self.refreshNotifications()
            }
        }
    }
    func openPrivacySettings() {
        let routes = ["x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders", "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension"]
        for route in routes { if let url = URL(string:route), NSWorkspace.shared.open(url) { return } }
        errorMessage = "Open System Settings → Privacy & Security → Files & Folders, review mavka-maint, then retry monitoring."
    }
    func openNotificationSettings() {
        if let url = URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension") { NSWorkspace.shared.open(url) }
    }
    func refreshLogin() {
        loginEnabled = SMAppService.mainApp.status == .enabled
        loginNeedsApproval = SMAppService.mainApp.status == .requiresApproval
    }
    func setLogin(_ enabled: Bool) {
        guard !demo else { return }
        do {
            if enabled { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
        } catch { errorMessage = "Login setting could not be changed: " + error.localizedDescription }
        refreshLogin()
    }
    func start() {
        monitoringRequested = true
        guard rulesReady else { detail = "Waiting for a valid rules file before monitoring."; return }
        guard process == nil else { return }
        guard !settings.folder.isEmpty else { selection = "Setup"; errorMessage = "Choose a log folder first."; return }
        guard activeRules > 0 else { selection = "Rules"; errorMessage = "Enable at least one matching rule."; return }
        if let bookmark = settings.bookmark {
            var stale = false
            if let url = try? URL(resolvingBookmarkData: bookmark, options: [.withSecurityScope, .withoutUI], relativeTo: nil, bookmarkDataIsStale: &stale) {
                if url.startAccessingSecurityScopedResource() { scopedURL = url }
                settings.folder = url.path
                if stale { settings.bookmark = try? url.bookmarkData(options: [.withSecurityScope], includingResourceValuesForKeys: nil, relativeTo: nil); save() }
            }
        }
        guard let executable = Bundle.main.url(forAuxiliaryExecutable: "mavka-maint") else { fail("The bundled watcher is missing. Reinstall mavka-maint."); return }
        let child = Process(); child.executableURL = executable; child.arguments = ["alert-stream"]
        child.environment = ["PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "HOME": NSHomeDirectory(), "LANG": "en_US.UTF-8"]
        let input = Pipe(), output = Pipe(), errors = Pipe()
        child.standardInput = input; child.standardOutput = output; child.standardError = errors
        generation = UUID(); let token = generation
        stream = Data(); stderr = Data(); receivedCompletion = false
        output.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            DispatchQueue.main.async { if self.generation == token { self.receive(data) } }
        }
        errors.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            DispatchQueue.main.async { if self.generation == token { self.stderr.append(data.prefix(max(0,4096-self.stderr.count))) } }
        }
        child.terminationHandler = { child in
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) {
                guard self.generation == token else { return }
                let completed = self.receivedCompletion && child.terminationStatus == 0
                let message = String(data:self.stderr,encoding:.utf8)?.trimmingCharacters(in:.whitespacesAndNewlines)
                self.stop()
                if completed { self.start() } // Renew the bounded 24-hour helper session.
                else { self.fail(message?.isEmpty == false ? message! : "Watcher stopped unexpectedly. Check the selected folder and start again.") }
            }
        }
        do {
            try child.run()
            process = child; control = input.fileHandleForWriting; outputPipe = output; errorPipe = errors
            let config = BackendConfig(scope:settings.folder,rules:settings.rules,cooldown:settings.cooldown,includeBrowserHelper:settings.includeBrowserHelper ?? false)
            var data = try JSONEncoder().encode(config); data.append(10)
            try control?.write(contentsOf:data)
            phase = "Starting"; detail = "Checking the selected folder…"; errorMessage = nil
        } catch { stop(); fail("Could not start the local watcher: " + error.localizedDescription) }
        statusChanged?()
    }
    func stop() {
        monitoringRequested = false
        generation = UUID(); demoGeneration = UUID()
        outputPipe?.fileHandleForReading.readabilityHandler = nil
        errorPipe?.fileHandleForReading.readabilityHandler = nil
        try? control?.close(); control = nil
        if let child = process, child.isRunning { child.terminate() }
        process = nil; outputPipe = nil; errorPipe = nil
        scopedURL?.stopAccessingSecurityScopedResource(); scopedURL = nil
        previews = []; previewStatus = ""
        phase = "Paused"; detail = "Monitoring is paused. Resume starts with new lines only."
        statusChanged?()
    }
    private func fail(_ message: String) {
        phase = "Needs attention"; detail = message; errorMessage = message
        addActivity(Activity(title:"Monitoring needs attention",level:.warning,count:0,detail:"Monitoring stopped. Check the selected folder and macOS permissions, then retry.",source:sourceName,kind:"status"))
        statusChanged?()
    }
    private func receive(_ data: Data) {
        stream.append(data)
        guard stream.count <= 128 * 1024 else { stop(); fail("Watcher output exceeded its limit."); return }
        while let newline = stream.firstIndex(of:10) {
            let line = stream.prefix(upTo:newline); stream.removeSubrange(...newline)
            guard let event = try? JSONDecoder().decode(BackendEvent.self,from:line) else { stop(); fail("Watcher returned invalid status data."); return }
            switch event.kind {
            case "ready":
                phase = "Monitoring"; files = event.files ?? 0; lastCheck = Date()
                detail = files == 0 ? "Waiting for .log files in the selected folder." : "Watching new lines in \(files) log file\(files == 1 ? "" : "s")."
                if demo { generateDemo() }
            case "heartbeat": files = event.files ?? 0; lastCheck = Date()
            case "complete": receivedCompletion = true
            case "match":
                guard let rule = settings.rules.first(where:{$0.id == event.ruleID}) else { continue }
                let count = event.count ?? 1
                totalMatches += count
                let item = Activity(date:ISO8601DateFormatter().date(from:event.time) ?? Date(),title:rule.name,level:rule.level,count:count,detail:event.evidence?.explanation ?? "Matched new log text. Credential access is unconfirmed.",source:sourceName,evidence:event.evidence,notification:demo ? "demo" : "pending")
                addActivity(item)
                if !demo { sendNotification(rule:rule,count:count,eventID:item.id) }
            case "notice": addActivity(Activity(title:"Inspection limit",level:.warning,count:event.count ?? 1,detail:event.message ?? "Some log data was skipped.",source:sourceName,kind:"notice"))
            default: break
            }
            statusChanged?()
        }
    }
    private func historyCommand(_ action: String, item: Activity? = nil, completion: @escaping (Result<EventHistory,Error>) -> Void) {
        do {
            let encoder = JSONEncoder(); encoder.dateEncodingStrategy = .iso8601
            let payload = try item.map { try encoder.encode($0) } ?? Data()
            historyPending += 1
            runAppHelper(["alert-history",action],payload:payload,isolatedDirectory:demo ? rulesDirectory : nil,queue:historyQueue,responseLimit:1024*1024) { [weak self] result in
                guard let self else { return }
                self.historyPending -= 1
                completion(result.flatMap { data in Result {
                    let decoder = JSONDecoder(); decoder.dateDecodingStrategy = .iso8601
                    return try decoder.decode(EventHistory.self,from:data)
                } })
            }
        } catch { completion(.failure(error)) }
    }
    private func loadHistory() {
        historyCommand("read") { [weak self] result in
            guard let self else { return }
            self.historyLoaded = true
            switch result {
            case .success(let document):
                var ids = Set<UUID>()
                self.activity = Array((self.activity + document.events).sorted { $0.date > $1.date }.filter { ids.insert($0.id).inserted }.prefix(500))
                self.totalMatches = self.activity.filter { $0.kind == "match" }.reduce(0) { $0 + $1.count }
            case .failure(let error): self.historyError = "Saved history could not be loaded. " + error.localizedDescription
            }
        }
    }
    func addActivity(_ item: Activity) {
        activity.insert(item,at:0)
        if activity.count > 500 { activity.removeLast(activity.count-500) }
        historyCommand("add",item:item) { [weak self] result in
            switch result {
            case .success: self?.historyError = nil
            case .failure(let error): self?.historyError = "Recent events are visible, but could not be saved. " + error.localizedDescription
            }
        }
    }
    func clearActivity() {
        guard !historyBusy else { return }
        historyBusy = true
        let ids = Set(activity.map(\.id))
        historyCommand("clear") { [weak self] result in
            guard let self else { return }
            self.historyBusy = false
            switch result {
            case .success:
                self.activity.removeAll { ids.contains($0.id) }
                self.totalMatches = self.activity.filter { $0.kind == "match" }.reduce(0) { $0 + $1.count }
                self.historyError = nil; NSApp.dockTile.badgeLabel = nil; self.statusChanged?()
            case .failure(let error): self.historyError = "History could not be cleared. " + error.localizedDescription
            }
        }
    }
    private func receipt(_ id: UUID?, _ status: String, _ feedback: String) {
        notificationFeedback = feedback
        guard let id else { return }
        if let i = activity.firstIndex(where:{$0.id == id}) { activity[i].notification = status }
        guard let data = try? JSONSerialization.data(withJSONObject:["id":id.uuidString,"notification":status]) else { return }
        historyPending += 1
        runAppHelper(["alert-history","notification"],payload:data,isolatedDirectory:demo ? rulesDirectory : nil,queue:historyQueue,responseLimit:1024*1024) { [weak self] result in
            guard let self else { return }; self.historyPending -= 1
            if case .failure(let error) = result { self.historyError = "Notification status could not be saved. " + error.localizedDescription }
        }
    }
    private func sendNotification(rule: AlertRule, count: Int, test: Bool = false, eventID: UUID? = nil) {
        if !test && !settings.notifications { receipt(eventID,"disabled","Notifications are disabled in rules.json."); return }
        if !test && rule.level.rank < settings.minimumLevel.rank { receipt(eventID,"below_threshold","This event is below the notification threshold."); return }
        // Check current permission for every event, avoiding a stale startup cache.
        UNUserNotificationCenter.current().getNotificationSettings { value in
            DispatchQueue.main.async {
                guard value.authorizationStatus == .authorized || value.authorizationStatus == .provisional else {
                    self.receipt(eventID,"not_authorized","macOS has not allowed notifications. Open Notification Settings."); return
                }
                let content = UNMutableNotificationContent()
                content.title = test ? "mavka-maint • Test notification" : "\(rule.level.title) • \(rule.name)"
                content.body = test ? "Notifications are connected. No log or vault was accessed for this test." : "\(count) new log line\(count == 1 ? "" : "s") matched. Open Events for evidence and delivery details."
                content.threadIdentifier = "mavka-maint-" + rule.id
                if self.settings.sound && rule.level != .info { content.sound = .default }
                let notificationID = UUID().uuidString
                let request = UNNotificationRequest(identifier:notificationID,content:content,trigger:nil)
                UNUserNotificationCenter.current().add(request) { error in
                    DispatchQueue.main.async {
                        if error != nil { self.receipt(eventID,"failed","macOS rejected the notification."); return }
                        self.receipt(eventID,"submitted","Submitted to macOS; checking Notification Center…")
                        DispatchQueue.main.asyncAfter(deadline:.now()+1) {
                            UNUserNotificationCenter.current().getDeliveredNotifications { delivered in
                                let found = delivered.contains { $0.request.identifier == notificationID }
                                DispatchQueue.main.async {
                                    self.receipt(eventID,found ? "in_center" : "not_found",found ? "Found in Notification Center. Banner visibility is not confirmed." : "Submitted, but not found in Notification Center (may be delayed, dismissed or suppressed).")
                                }
                            }
                        }
                    }
                }
                if !test && rule.level == .critical { NSApp.dockTile.badgeLabel = "!" }
            }
        }
    }
    private func refreshPreview() {
        guard !rulesClosing, running, settings.processPreview == true, !demo else { previews=[]; return }
        guard !previewBusy else { return }; previewBusy=true
        let token=generation
        runAppHelper(["op-preview"],responseLimit:64*1024) { [weak self] result in
            guard let self else { return }; self.previewBusy=false
            guard self.generation == token, self.settings.processPreview == true else { return }
            switch result {
            case .success(let data):
                if let snapshot=try? JSONDecoder().decode(OPSnapshot.self,from:data) {
                    self.previews=snapshot.processes
                    self.previewStatus=snapshot.limited ? "Inspection limit reached; some processes may be missing." : "Checking your running op processes every second."
                } else { self.previews=[]; self.previewStatus="Process preview returned invalid data." }
            case .failure: self.previews=[]; self.previewStatus="Process preview unavailable. Log monitoring continues."
            }
        }
    }
    func testNotification() {
        sendNotification(rule:AlertRule(name:"Notification test",pattern:"test",level:.warning),count:1,test:true)
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification, withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner,.list,.sound])
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        DispatchQueue.main.async { self.selection = "Events"; NSApp.activate(ignoringOtherApps:true); NSApp.windows.first?.makeKeyAndOrderFront(nil) }
        completionHandler()
    }
    func testRules(_ sample: String, rules: [AlertRule]? = nil, completion: ((Bool) -> Void)? = nil) {
        guard !testing else { return }
        testing = true; testResult = "Checking…"
        let selected = rules ?? settings.rules
        guard let executable = Bundle.main.url(forAuxiliaryExecutable:"mavka-maint"),
              var data = try? JSONEncoder().encode(BackendConfig(scope:"",rules:selected,cooldown:30,sample:sample)) else { testing = false; completion?(false); return }
        data.append(10)
        guard data.count < 128 * 1024 else {
            testing = false; testResult = "Rules and sample exceed the 128 KiB input limit."; completion?(false); return
        }
        DispatchQueue.global(qos:.userInitiated).async {
            let child = Process(), input = Pipe(), output = Pipe(), errors = Pipe()
            child.executableURL = executable; child.arguments = ["alert-test"]
            child.environment = ["PATH":"/usr/bin:/bin", "HOME":NSHomeDirectory()]
            child.standardInput = input; child.standardOutput = output; child.standardError = errors
            var result = "", success = false
            do {
                try child.run()
                DispatchQueue.global().asyncAfter(deadline:.now()+5) { if child.isRunning { child.terminate() } }
                try input.fileHandleForWriting.write(contentsOf:data); try input.fileHandleForWriting.close()
                let received = output.fileHandleForReading.readDataToEndOfFile()
                let failures = errors.fileHandleForReading.readDataToEndOfFile()
                child.waitUntilExit(); success = child.terminationStatus == 0
                if success {
                    let events = received.split(separator:10).compactMap { try? JSONDecoder().decode(BackendEvent.self,from:Data($0)) }
                    let names = events.filter{$0.kind == "match"}.compactMap { event in selected.first{$0.id == event.ruleID}.map{ "\($0.level.title): \($0.name)" } }
                    result = names.isEmpty ? "No rules matched this text." : names.joined(separator:" • ")
                } else { result = String(data:failures.prefix(4096),encoding:.utf8) ?? "Rule validation failed." }
            } catch { result = "Could not run the rule tester: " + error.localizedDescription }
            DispatchQueue.main.async { self.testing = false; self.testResult = result; completion?(success) }
        }
    }
    func applyRule(_ rule: AlertRule, baseRevision: String, completion: @escaping () -> Void) {
        errorMessage = nil
        guard baseRevision == rulesRevision else { errorMessage = "Rules changed while this editor was open. Cancel and reopen the rule before saving."; return }
        var candidate = RulesDocument(settings:settings)
        if let index = candidate.rules.firstIndex(where:{$0.id == rule.id}) { candidate.rules[index] = rule } else { candidate.rules.append(rule) }
        publishRules(candidate,completion:completion)
    }
    func generateDemo() {
        let token = UUID(); demoGeneration = token
        let lines = ["CLI authorization requested for synthetic fixture\n", "ERROR access denied in synthetic fixture\n", "export mentioned in synthetic fixture\n"]
        for (i,line) in lines.enumerated() {
            DispatchQueue.main.asyncAfter(deadline:.now()+Double((i+1)*2)) {
                guard self.demoGeneration == token, self.running else { return }
                let url = URL(fileURLWithPath:self.settings.folder).appendingPathComponent("example.log")
                if let handle = try? FileHandle(forWritingTo:url) { _ = try? handle.seekToEnd(); try? handle.write(contentsOf:Data(line.utf8)); try? handle.close() }
            }
        }
    }
    func shutdown() { rulesClosing = true; previewTimer?.invalidate(); rulesTimer?.invalidate(); rulesTimer = nil; stop(); if let root = demoRoot { try? FileManager.default.removeItem(at:root) } }
}
