import Foundation
import Darwin

struct RuleNotifications: Codable, Equatable {
    var enabled: Bool
    var minimumLevel: AlertLevel
    var sound: Bool
}
struct RulesDocument: Codable, Equatable {
    var version = 1
    var processPreview: Bool
    var includeBrowserHelper: Bool
    var cooldownSeconds: Int
    var notifications: RuleNotifications
    var rules: [AlertRule]
    init(settings: AppSettings) {
        processPreview = settings.processPreview ?? false
        includeBrowserHelper = settings.includeBrowserHelper ?? false
        cooldownSeconds = settings.cooldown
        notifications = RuleNotifications(enabled:settings.notifications,minimumLevel:settings.minimumLevel,sound:settings.sound)
        rules = settings.rules
    }
    func merge(into settings: inout AppSettings) {
        settings.processPreview = processPreview
        settings.includeBrowserHelper = includeBrowserHelper
        settings.rules = rules
        settings.cooldown = cooldownSeconds
        settings.notifications = notifications.enabled
        settings.minimumLevel = notifications.minimumLevel
        settings.sound = notifications.sound
    }
}
struct RulesFileState: Decodable {
    var revision: String
    var config: RulesDocument
}
struct RulesFileError: LocalizedError {
    var message: String
    var errorDescription: String? { message }
}

// Uses the same Go parser and file checks as the public terminal commands.
func runRulesFileCommand(_ arguments: [String], document: RulesDocument? = nil, isolatedDirectory: String? = nil, completion: @escaping (Result<RulesFileState, Error>) -> Void) {
    do {
        let payload = try document.map { try JSONEncoder().encode($0) } ?? Data()
        runAppHelper(["alerts"] + arguments,payload:payload,isolatedDirectory:isolatedDirectory) { result in
            completion(result.flatMap { data in Result { try JSONDecoder().decode(RulesFileState.self,from:data) } })
        }
    } catch { completion(.failure(error)) }
}

// The archive uses a serial queue so writes, clear, and reload cannot reorder.
// All helper commands are fixed protocols; no raw logs enter this channel.
func runAppHelper(_ arguments: [String], payload: Data = Data(), isolatedDirectory: String? = nil, queue: DispatchQueue = DispatchQueue.global(qos:.utility), responseLimit: Int = 128 * 1024, completion: @escaping (Result<Data, Error>) -> Void) {
    guard let executable = Bundle.main.url(forAuxiliaryExecutable:"mavka-maint") else {
        completion(.failure(RulesFileError(message:"The bundled helper is missing."))); return
    }
    guard payload.count <= 128 * 1024 else { completion(.failure(RulesFileError(message:"Request exceeds the 128 KiB limit."))); return }
    queue.async {
        let child = Process(), input = Pipe(), output = Pipe(), errors = Pipe()
        child.executableURL = executable; child.arguments = arguments
        child.environment = ["PATH":"/usr/bin:/bin", "HOME":NSHomeDirectory(), "LANG":"en_US.UTF-8"]
        if let isolatedDirectory { child.environment?["MAVKA_ALERTS_HOME"] = isolatedDirectory }
        child.standardInput = input; child.standardOutput = output; child.standardError = errors
        let result: Result<Data, Error>
        do {
            try child.run()
            defer {
                try? input.fileHandleForWriting.close()
                try? output.fileHandleForReading.close()
                try? errors.fileHandleForReading.close()
                if child.isRunning { child.terminate() }
            }
            DispatchQueue.global().asyncAfter(deadline:.now()+5) {
                if child.isRunning { child.terminate() }
                DispatchQueue.global().asyncAfter(deadline:.now()+1) {
                    if child.isRunning { kill(child.processIdentifier, SIGKILL) }
                }
            }
            if !payload.isEmpty { try input.fileHandleForWriting.write(contentsOf:payload) }
            try input.fileHandleForWriting.close()
            let bytes = output.fileHandleForReading.readDataToEndOfFile()
            let failures = errors.fileHandleForReading.readDataToEndOfFile()
            child.waitUntilExit()
            guard child.terminationStatus == 0 else {
                throw RulesFileError(message:String(data:failures.prefix(4096),encoding:.utf8)?.trimmingCharacters(in:.whitespacesAndNewlines) ?? "Local helper failed.")
            }
            guard bytes.count <= responseLimit else { throw RulesFileError(message:"Helper response exceeded its limit.") }
            result = .success(bytes)
        } catch { result = .failure(error) }
        DispatchQueue.main.async { completion(result) }
    }
}
