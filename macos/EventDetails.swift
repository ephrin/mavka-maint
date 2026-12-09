import SwiftUI
import AppKit

struct LogEvidence: Codable {
    var file: String
    var kind: String
    var loggedAt: String?
    var pid: Int?
    var explanation: String {
        switch kind {
        case "cli_request": return "The log reports a CLI request received for session/process validation. The command and approval outcome are not recorded here."
        case "process_validation": return "The log reports a process code-signature check. This does not establish that CLI access was requested or granted."
        case "signature_validated": return "The log reports successful signing-information validation. This is not an account access grant."
        case "message_to_process": return "The helper reports a message sent to a process. Its content and authorization outcome are not recorded here."
        default: return "A configured pattern matched. No recognized request details were available in this sample."
        }
    }
}
struct OPTarget: Decodable {
    var vault: String
    var item: String
    var fields: [String]
}
struct OPPreview: Decodable, Identifiable {
    var pid: Int
    var summary: String
    var detail: String
    var target: OPTarget?
    var id: Int { pid }
}
struct OPSnapshot: Decodable {
    var processes: [OPPreview]
    var limited: Bool
}
extension Activity {
    var legacyCLI: Bool { evidence == nil && title == "CLI authorization" }
    var displayTitle: String { legacyCLI ? "Legacy CLI keyword match" : title }
    var notificationDescription: String {
        switch notification {
        case "pending": return "Delivery check was pending; no final result recorded."
        case "disabled": return "Disabled by rules.json."
        case "below_threshold": return "Below the configured notification level."
        case "not_authorized": return "Not allowed by macOS notification permission."
        case "submitted": return "Submitted to macOS; no final delivery observation recorded."
        case "in_center": return "Found in Notification Center. This does not confirm a visible banner."
        case "not_found": return "Submitted, but not found in Notification Center after one second. It may have been delayed, dismissed or suppressed."
        case "failed": return "macOS rejected the notification."
        case "demo": return "Synthetic demo: no notification sent."
        default: return "Delivery was not recorded by this app version."
        }
    }
}
struct EventDetails: View {
    let item: Activity
    var body: some View {
        DisclosureGroup("Details & notification") {
            VStack(alignment:.leading,spacing:9) {
                if item.legacyCLI {
                    Text("Earlier versions used cli|authorization, which also matches client. This legacy label does not establish a CLI request or an approval.").foregroundStyle(.orange)
                }
                if let evidence=item.evidence {
                    Text(evidence.explanation)
                    Text("Sample source: \(evidence.file)").font(.system(size:11,design:.monospaced))
                    Text("Log timestamp: \(evidence.loggedAt ?? "Not recorded with a timezone")")
                    if let pid=evidence.pid { Text("Process ID in log: \(pid) (may have been reused since)") }
                    Text("One representative matching line per group. Counts are matching lines, not distinct requests.").foregroundStyle(.secondary)
                }
                Text("Notification: \(item.notificationDescription)")
                Text("Command, item/field values and grant outcome: not established by these diagnostic logs.").foregroundStyle(.secondary)
                Text("For completed CLI commands: 1Password → Developer → CLI → Activity. Info notifications have no sound; banners follow Focus and display-sharing settings.").foregroundStyle(.secondary)
            }.font(.system(size:11)).frame(maxWidth:.infinity,alignment:.leading).padding(.top,8).textSelection(.enabled)
        }.font(.system(size:11))
    }
}
struct RequestPreviewView: View {
    @ObservedObject var store: AlertStore
    var body: some View {
        VStack(alignment:.leading,spacing:12) {
            if store.previews.isEmpty {
                HStack { Label(store.running ? "CLI preview on · No running request observed" : "CLI preview on · Start monitoring to inspect requests",systemImage:"eye"); Spacer() }.foregroundStyle(.secondary)
                if store.previewStatus.contains("unavailable") || store.previewStatus.contains("limit") { Text(store.previewStatus).foregroundStyle(.orange) }
            } else {
                HStack {
                    Label("Live CLI request preview",systemImage:"eye").font(.headline)
                    Spacer()
                    Button("Open 1Password") { NSWorkspace.shared.open(URL(fileURLWithPath:"/Applications/1Password.app")) }
                }
                ForEach(store.previews) { preview in
                    VStack(alignment:.leading,spacing:6) {
                        Text(preview.summary).font(.system(size:13,weight:.semibold,design:.monospaced)).textSelection(.enabled)
                        Text("PID \(preview.pid) · Running process observation · Approval status unknown").foregroundStyle(.secondary)
                        if let target=preview.target {
                            VStack(alignment:.leading,spacing:7) {
                                selectorRow("Vault",target.vault)
                                selectorRow("Item",target.item)
                                selectorRow("Requested fields / output",target.fields.joined(separator:", "))
                            }.padding(.vertical,5).textSelection(.enabled)
                        }
                        Text(preview.detail).foregroundStyle(.secondary)
                    }.padding(12).frame(maxWidth:.infinity,alignment:.leading).background(Color.teal.opacity(0.07),in:RoundedRectangle(cornerRadius:8))
                }
                Text("If a 1Password prompt is waiting, this can show the command still running before you approve. The prompt grants account access to the session, not only this command. Later commands can reuse that grant.")
                Text("Observations are not authenticated or linked to a specific prompt. Vault/item names and requested field labels are visible for supported read commands. Secret values, tokens and unsupported arguments stay hidden. Short commands can be missed; previews are not saved.").foregroundStyle(.secondary)
                if !store.previewStatus.isEmpty { Text(store.previewStatus).foregroundStyle(.tertiary) }
            }
        }.font(.system(size:11)).padding(18).card()
    }
    private func selectorRow(_ label: String,_ value: String) -> some View {
        HStack(alignment:.top,spacing:12) {
            Text(label).foregroundStyle(.secondary).frame(width:145,alignment:.leading)
            Text(verbatim:value).font(.system(size:12,weight:.medium,design:.monospaced)).fixedSize(horizontal:false,vertical:true)
            Spacer(minLength:0)
        }
    }
}
