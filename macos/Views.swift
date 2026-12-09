import SwiftUI
import AppKit
import ServiceManagement

// Use the property-wrapper type, avoiding the SDK 27 State macro plugin.
typealias ViewState<Value> = SwiftUI.State<Value>

private let accent = Color(red:0.05,green:0.57,blue:0.49)
private let muted = Color.secondary

struct MainView: View {
    @ObservedObject var store: AlertStore
    var body: some View {
        HStack(spacing:0) {
            sidebar
            Divider()
            VStack(alignment:.leading,spacing:0) {
                HStack {
                    VStack(alignment:.leading,spacing:5) {
                        Text(store.selection).font(.system(size:27,weight:.bold))
                        Text(subtitle).foregroundStyle(.secondary).font(.system(size:13))
                    }
                    Spacer()
                    if store.demo { Text("DEMO • SYNTHETIC LOGS").font(.system(size:10,weight:.bold)).foregroundStyle(.orange).padding(8).background(.orange.opacity(0.10),in:Capsule()) }
                    statusBadge
                }.padding(.horizontal,28).padding(.top,30).padding(.bottom,23)
                Divider()
                ScrollView {
                    VStack(alignment:.leading,spacing:20) {
                        if let error = store.errorMessage {
                            HStack(alignment:.top,spacing:10) {
                                Image(systemName:"exclamationmark.triangle.fill").foregroundStyle(.orange)
                                Text(error).font(.system(size:12)).textSelection(.enabled)
                                Spacer()
                                Button { store.errorMessage = nil } label: { Image(systemName:"xmark") }.buttonStyle(.plain).accessibilityLabel("Dismiss message")
                            }.padding(14).background(.orange.opacity(0.10),in:RoundedRectangle(cornerRadius:10))
                            if store.phase == "Needs attention" {
                                HStack { Button("Open Privacy Settings",action:store.openPrivacySettings); Button("Choose folder again…",action:store.chooseFolder); Button("Retry monitoring",action:store.start) }.font(.system(size:12))
                            }
                        }
                        switch store.selection {
                        case "Rules": RulesView(store:store)
                        case "Events": ActivityView(store:store)
                        case "Settings": SettingsView(store:store)
                        default: overview
                        }
                    }.padding(28)
                }
                Divider()
                HStack(spacing:7) {
                    Image(systemName:"lock.shield").foregroundStyle(accent)
                    Text("Local matching · No uploads · Raw log text stays out of alerts")
                    Spacer()
                    Text("mavka-maint \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "")").foregroundStyle(.tertiary)
                }.font(.system(size:10)).foregroundStyle(.secondary).padding(.horizontal,28).padding(.vertical,12)
            }.background(Color(nsColor:.windowBackgroundColor))
        }.frame(minWidth:980,minHeight:680).tint(accent)
    }
    private var subtitle: String {
        switch store.selection {
        case "Rules": return "Give the log patterns you care about the right level of attention."
        case "Events": return "Recent events of interest, saved locally so missed alerts stay visible."
        case "Settings": return "Control notifications, startup, and how alerts are grouped."
        default: return "Choose logs and check access before monitoring."
        }
    }
    private var sidebar: some View {
        VStack(alignment:.leading,spacing:25) {
            HStack(spacing:10) {
                Image(systemName:"shield.lefthalf.filled").font(.system(size:25)).foregroundStyle(accent)
                VStack(alignment:.leading,spacing:3) {
                    Text("mavka-maint").font(.system(size:16,weight:.bold))
                    Text("LOG ALERTS").font(.system(size:9,weight:.semibold)).tracking(1.7).foregroundStyle(.secondary)
                }
            }.padding(.top,34).padding(.horizontal,20)
            VStack(spacing:5) {
                nav("Events","waveform.path")
                nav("Rules","slider.horizontal.3")
                nav("Setup","square.grid.2x2")
                nav("Settings","gearshape")
            }.padding(.horizontal,12)
            Spacer()
            VStack(alignment:.leading,spacing:10) {
                HStack(spacing:6) {
                    Circle().fill(store.phase == "Monitoring" ? accent : Color.secondary).frame(width:6,height:6)
                    Text(store.phase).font(.system(size:12,weight:.medium))
                }
                Text("Closing the window keeps the app in your menu bar. Quit stops monitoring.")
                    .font(.system(size:11)).foregroundStyle(.secondary).fixedSize(horizontal:false,vertical:true)
            }.padding(18).background(Color.primary.opacity(0.035),in:RoundedRectangle(cornerRadius:12)).padding(12)
        }.frame(width:205).frame(maxHeight:.infinity).background(Color(nsColor:.underPageBackgroundColor))
    }
    private func nav(_ title: String,_ icon: String) -> some View {
        Button { store.selection = title } label: {
            HStack(spacing:12) { Image(systemName:icon).frame(width:18); Text(title); Spacer() }
                .font(.system(size:13,weight:store.selection == title ? .semibold : .regular))
                .padding(.horizontal,14).padding(.vertical,11)
                .foregroundStyle(store.selection == title ? accent : .primary)
                .background(store.selection == title ? accent.opacity(0.12) : .clear,in:RoundedRectangle(cornerRadius:8))
        }.buttonStyle(.plain)
    }
    private var statusBadge: some View {
        HStack(spacing:7) {
            Circle().fill(store.phase == "Monitoring" ? accent : .secondary).frame(width:7,height:7)
            Text(store.phase).font(.system(size:11,weight:.semibold))
        }.padding(.horizontal,12).padding(.vertical,8).background(Color.primary.opacity(0.05),in:Capsule())
    }
    private var overview: some View {
        VStack(alignment:.leading,spacing:20) {
            VStack(alignment:.leading,spacing:20) {
                HStack(alignment:.top) {
                    VStack(alignment:.leading,spacing:8) {
                        Text(store.running ? "Your logs, on watch." : "Know when your logs change.").font(.system(size:23,weight:.semibold))
                        Text(store.running ? store.detail : "Choose a folder, tune your rules, and let mavka-maint watch for new matching lines.")
                            .font(.system(size:13)).foregroundStyle(.secondary).fixedSize(horizontal:false,vertical:true)
                    }
                    Spacer(minLength:25)
                    Image(systemName:store.running ? "waveform.path.ecg" : "bell.badge").font(.system(size:36,weight:.light)).foregroundStyle(accent)
                }
                HStack {
                    Button(store.running ? "Pause monitoring" : "Start monitoring") { store.running ? store.stop() : store.start() }
                        .buttonStyle(.borderedProminent).controlSize(.large)
                    if store.running { Text("New lines only").font(.system(size:11)).foregroundStyle(.secondary) }
                    Spacer()
                    Text("\(store.activeRules) rules enabled").font(.system(size:12)).foregroundStyle(.secondary)
                }
            }.padding(24).background(accent.opacity(0.055),in:RoundedRectangle(cornerRadius:14)).overlay(RoundedRectangle(cornerRadius:14).stroke(accent.opacity(0.18)))
            HStack(spacing:12) {
                metric("LOG FILES",String(store.files),"doc.text")
                metric("MATCHED LINES",String(store.totalMatches),"waveform.path")
                metric("NOTIFICATIONS",store.notificationStatus,"bell")
            }
            VStack(alignment:.leading,spacing:18) {
                Text("SETUP").font(.system(size:10,weight:.bold)).tracking(1.6).foregroundStyle(.secondary)
                setupRow(number:"1",title:"Choose your logs",detail:store.settings.folder.isEmpty ? "Select 1Password’s logs folder, or another specific application log folder." : store.settings.folder,done:!store.settings.folder.isEmpty,actionTitle:store.settings.folder.isEmpty ? "Choose folder…" : "Change…",action:store.chooseFolder)
                Divider()
                setupRow(number:"2",title:"Allow notifications",detail:store.notificationFeedback.isEmpty ? "Native macOS banners, under the mavka-maint app name." : store.notificationFeedback,done:store.notificationsAllowed,actionTitle:store.notificationsAllowed ? "Send test" : "Enable…",action: { store.notificationsAllowed ? store.testNotification() : store.requestNotifications() })
                Divider()
                setupRow(number:"3",title:"Set your matching rules",detail:"Contains or regex · Info, Warning, and Critical · Per-rule grouping",done:store.activeRules>0,actionTitle:"Edit rules",action:{store.selection = "Rules"})
            }.padding(20).card()
            HStack(alignment:.top,spacing:10) {
                Image(systemName:"info.circle").foregroundStyle(.secondary)
                Text("A matching log line is a signal, not proof of a credential access. 1Password diagnostics may not record every item or field read. Match event names and labels, never password or token values.")
                    .font(.system(size:11)).foregroundStyle(.secondary).fixedSize(horizontal:false,vertical:true)
            }

        }
    }
    private func metric(_ label: String,_ value: String,_ symbol: String) -> some View {
        VStack(alignment:.leading,spacing:10) {
            HStack { Text(label).font(.system(size:9,weight:.semibold)).tracking(1); Spacer(); Image(systemName:symbol).font(.system(size:12)) }.foregroundStyle(.secondary)
            Text(value).font(.system(size:21,weight:.semibold)).lineLimit(1).minimumScaleFactor(0.7)
        }.padding(16).frame(maxWidth:.infinity,alignment:.leading).card()
    }
    private func setupRow(number:String,title:String,detail:String,done:Bool,actionTitle:String,action:@escaping ()->Void) -> some View {
        HStack(alignment:.center,spacing:13) {
            ZStack { Circle().fill(done ? accent.opacity(0.12) : Color.primary.opacity(0.06)).frame(width:28,height:28)
                if done { Image(systemName:"checkmark").font(.system(size:11,weight:.bold)).foregroundStyle(accent) } else { Text(number).font(.system(size:12,weight:.medium)).foregroundStyle(.secondary) }
            }
            VStack(alignment:.leading,spacing:5) { Text(title).font(.system(size:13,weight:.semibold)); Text(detail).font(.system(size:11)).foregroundStyle(.secondary).lineLimit(3).textSelection(.enabled) }
            Spacer(minLength:10)
            Button(actionTitle,action:action).controlSize(.regular)
        }
    }
}

struct RulesView: View {
    @ObservedObject var store: AlertStore
    @ViewState private var editing: AlertRule?
    @ViewState private var sample = "CLI authorization requested"
    var body: some View {
        VStack(alignment:.leading,spacing:18) {
            RulesFilePanel(store:store)
            HStack { Text("\(store.settings.rules.count) matching rules").font(.headline); Spacer(); Button {editing = AlertRule()} label:{Label("Add rule",systemImage:"plus")}.buttonStyle(.borderedProminent).disabled(store.settings.rules.count>=50) }
            if store.settings.rules.isEmpty {
                VStack(spacing:10) { Image(systemName:"slider.horizontal.3").font(.largeTitle).foregroundStyle(.secondary); Text("No matching rules yet").font(.headline); Button("Add your first rule"){editing = AlertRule()} }.frame(maxWidth:.infinity).padding(35).card()
            }
            ForEach(store.settings.rules) { rule in
                HStack(spacing:14) {
                    Toggle("Enable \(rule.name)",isOn:Binding(get:{store.settings.rules.first{$0.id==rule.id}?.enabled ?? false},set:{enabled in if let i=store.settings.rules.firstIndex(where:{$0.id==rule.id}) {store.settings.rules[i].enabled=enabled;store.changedSettings()}})).labelsHidden().toggleStyle(.switch).controlSize(.small)
                    VStack(alignment:.leading,spacing:7) {
                        HStack {Text(rule.name).font(.system(size:13,weight:.semibold)); LevelPill(level:rule.level)}
                        Text(rule.pattern).font(.system(size:12,design:.monospaced)).foregroundStyle(.secondary).lineLimit(2)
                        Text("\(rule.mode == "regex" ? "Regular expression" : "Contains text") · \(rule.caseSensitive ? "Case sensitive" : "Ignore case")").font(.system(size:10)).foregroundStyle(.tertiary)
                    }
                    Spacer()
                    Button("Edit"){editing=rule}
                    Button {store.settings.rules.removeAll{$0.id==rule.id};store.changedSettings()} label:{Image(systemName:"trash")}.buttonStyle(.plain).foregroundStyle(.secondary).accessibilityLabel("Delete \(rule.name)")
                }.padding(18).card().opacity(rule.enabled ? 1 : 0.55)
            }
            Text("Every matching rule can alert. Rule changes restart monitoring from the current end of each file.").font(.system(size:11)).foregroundStyle(.secondary)
            VStack(alignment:.leading,spacing:12) {
                Text("Try your rules").font(.headline)
                Text("Enter sample event text. This stays local and is not saved.").font(.system(size:11)).foregroundStyle(.secondary)
                TextField("Sample log text",text:$sample).textFieldStyle(.roundedBorder).onChange(of:sample){if $0.utf8.count>4096 {sample=String($0.prefix(1024))}}
                HStack { Button(store.testing ? "Testing…" : "Test rules"){store.testRules(sample)}.disabled(store.testing); Text(store.testResult).font(.system(size:11)).foregroundStyle(.secondary).textSelection(.enabled) }
            }.padding(20).card()
        }.disabled(store.rulesBusy || !store.rulesReady).sheet(item:$editing) { rule in RuleEditor(store:store,rule:rule,baseRevision:store.rulesRevision) }
    }
}
struct RuleEditor: View {
    @ObservedObject var store: AlertStore
    @ViewState var rule: AlertRule
    @ViewState var baseRevision: String
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        VStack(alignment:.leading,spacing:20) {
            Text("Matching rule").font(.title2.bold())
            Text("Match event names or labels. Never enter secret values.").font(.system(size:12)).foregroundStyle(.secondary)
            Form {
                TextField("Rule name",text:$rule.name)
                TextField("Text or pattern",text:$rule.pattern)
                Picker("Match using",selection:$rule.mode){Text("Contains text").tag("contains");Text("Regular expression (Go / RE2)").tag("regex")}
                Picker("Alert level",selection:$rule.level){ForEach(AlertLevel.allCases){Text($0.title).tag($0)}}.pickerStyle(.segmented)
                Toggle("Match case",isOn:$rule.caseSensitive)
                Toggle("Rule enabled",isOn:$rule.enabled)
            }.textFieldStyle(.roundedBorder)
            Text("Critical is an app severity. Alerts still respect macOS Focus and notification settings.").font(.system(size:11)).foregroundStyle(.secondary)
            if let error=store.errorMessage {Text(error).font(.system(size:11)).foregroundStyle(.red).fixedSize(horizontal:false,vertical:true)}
            HStack {Spacer();Button("Cancel"){store.errorMessage = nil; dismiss()}.keyboardShortcut(.cancelAction);Button(store.testing ? "Checking…" : "Save rule"){store.applyRule(rule,baseRevision:baseRevision){dismiss()}}.keyboardShortcut(.defaultAction).buttonStyle(.borderedProminent).disabled(store.testing || store.rulesBusy || rule.pattern.trimmingCharacters(in:.whitespacesAndNewlines).isEmpty || rule.name.trimmingCharacters(in:.whitespacesAndNewlines).isEmpty)}
        }.padding(28).frame(width:500).tint(accent)
    }
}
struct ActivityView: View {
    @ObservedObject var store: AlertStore
    @ViewState private var level = "all"
    @ViewState private var search = ""
    @ViewState private var confirmClear = false
    private var visible: [Activity] {
        store.activity.filter { (level == "all" || $0.level.rawValue == level) && (search.isEmpty || ($0.title + " " + $0.source + " " + $0.detail).localizedCaseInsensitiveContains(search)) }
    }
    var body: some View {
        VStack(alignment:.leading,spacing:16) {
            if store.settings.processPreview == true { RequestPreviewView(store:store) }
            HStack(spacing:12) {
                Circle().fill(store.running ? accent : Color.secondary).frame(width:8,height:8)
                VStack(alignment:.leading,spacing:4) {
                    Text(store.settings.folder.isEmpty ? "No log folder selected" : store.sourceName).font(.system(size:13,weight:.semibold))
                    Text(store.detail).font(.system(size:11)).foregroundStyle(.secondary).lineLimit(2)
                }
                Spacer()
                Button("Setup"){store.selection="Setup"}
                Button(store.running ? "Pause" : "Start monitoring"){store.running ? store.stop() : store.start()}.buttonStyle(.borderedProminent)
            }.padding(16).card()
            HStack {
                Text("\(visible.count) event\(visible.count == 1 ? "" : "s")").font(.headline)
                Text("Newest first").font(.system(size:11)).foregroundStyle(.secondary)
                Spacer()
                Button("Clear history…"){confirmClear=true}.disabled(!store.historyLoaded || store.historyBusy || (store.activity.isEmpty && store.historyError == nil))
            }
            HStack(spacing:12) {
                TextField("Search events",text:$search).textFieldStyle(.roundedBorder)
                Picker("Level",selection:$level) { Text("All levels").tag("all");ForEach(AlertLevel.allCases) {Text($0.title).tag($0.rawValue)} }.frame(width:180)
            }
            if let error=store.historyError { Text(error).font(.system(size:11)).foregroundStyle(.orange).textSelection(.enabled) }
            if !store.historyLoaded { ProgressView("Loading saved events…").font(.system(size:12)) }
            else if visible.isEmpty {
                VStack(spacing:13) {
                    Image(systemName:"waveform.path").font(.system(size:40,weight:.light)).foregroundStyle(accent)
                    Text(store.activity.isEmpty ? "Waiting for events of interest" : "No events match this filter").font(.title3.bold())
                    Text(store.activity.isEmpty ? "New log lines matching your rules appear here, even when notifications are off or missed." : "Try another level or search.").foregroundStyle(.secondary).font(.system(size:12)).multilineTextAlignment(.center)
                    if store.settings.folder.isEmpty { Button("Choose log folder…",action:store.chooseFolder) }
                }.frame(maxWidth:.infinity).padding(.vertical,42).card()
            }
            ForEach(visible) {ActivityRow(item:$0)}
            Text("Keeps the latest 500 events privately on this Mac across restarts. Stores summaries, bounded source evidence and notification status; never raw log lines or vault values.").font(.system(size:11)).foregroundStyle(.secondary)
        }.confirmationDialog("Clear saved event history?",isPresented:$confirmClear,titleVisibility:.visible) {
            Button("Clear history",role:.destructive,action:store.clearActivity)
            Button("Cancel",role:.cancel) {}
        } message: { Text("This removes the saved events from this Mac. Monitoring and your rules stay active.") }
    }
}
struct ActivityRow: View {
    let item: Activity
    var body: some View {
        VStack(alignment:.leading,spacing:12) {
        HStack(alignment:.top,spacing:13) {
            Image(systemName:item.level.symbol).foregroundStyle(item.level.color).font(.system(size:18)).frame(width:25).padding(.top,2)
            VStack(alignment:.leading,spacing:6) {HStack {Text(item.displayTitle).font(.system(size:13,weight:.semibold));LevelPill(level:item.level)};Text(item.detail).font(.system(size:11)).foregroundStyle(.secondary);Text(item.source).font(.system(size:10)).foregroundStyle(.tertiary)}
            Spacer()
            VStack(alignment:.trailing,spacing:6) {Text(item.date,format:.dateTime.month(.abbreviated).day().hour().minute().second()).font(.system(size:11,design:.monospaced)).foregroundStyle(.secondary);Text(item.kind == "status" ? "Status" : "\(item.count) match\(item.count==1 ? "" : "es")").font(.system(size:10)).foregroundStyle(.secondary)}
        }
        EventDetails(item:item)
        }.padding(16).card()
    }
}
struct SettingsView: View {
    @ObservedObject var store: AlertStore
    var body: some View {
        VStack(alignment:.leading,spacing:20) {
            VStack(alignment:.leading,spacing:12) {
                Text("Log folder access").font(.headline)
                Toggle("Include the BrowserHelper subfolder",isOn:Binding(get:{store.settings.includeBrowserHelper ?? false},set:{store.settings.includeBrowserHelper=$0;store.changedSettings()})).disabled(!store.rulesReady || store.rulesBusy)
                Text("1Password records explicit CLI request markers there. This reads only .log files in that one child folder, using the selected folder’s access.").font(.system(size:11)).foregroundStyle(.secondary)
                Toggle("Preview my running op commands",isOn:Binding(get:{store.settings.processPreview ?? false},set:{store.settings.processPreview=$0;store.changedSettings()})).disabled(!store.rulesReady || store.rulesBusy)
                Text("While monitoring: shows vault/item names and field selectors for supported read commands. Secret values and tokens stay hidden. Previews stay live only; no command output is read or saved.").font(.system(size:11)).foregroundStyle(.secondary)
                Text(store.settings.folder.isEmpty ? "No folder selected." : store.settings.folder).font(.system(size:11,design:.monospaced)).foregroundStyle(.secondary).textSelection(.enabled)
                HStack {Button("Open Privacy Settings",action:store.openPrivacySettings);Button("Choose folder again…",action:store.chooseFolder)}
                Text("Review mavka-maint in macOS Privacy & Security → Files & Folders, then retry monitoring. macOS controls access; this app cannot grant itself permission.").font(.system(size:11)).foregroundStyle(.secondary)
            }.padding(22).card()
            VStack(alignment:.leading,spacing:18) {
                Text("Notifications").font(.headline)
                RulesFilePanel(store:store)
                Toggle("Show notifications for matching rules",isOn:Binding(get:{store.settings.notifications},set:{store.settings.notifications=$0;store.changedSettings()}))
                Picker("Notify from level",selection:Binding(get:{store.settings.minimumLevel},set:{store.settings.minimumLevel=$0;store.changedSettings()})){ForEach(AlertLevel.allCases){Text($0.title).tag($0)}}
                Toggle("Play a sound for Warning and Critical alerts",isOn:Binding(get:{store.settings.sound},set:{store.settings.sound=$0;store.changedSettings()}))
                Picker("Group repeated matches per rule",selection:Binding(get:{store.settings.cooldown},set:{store.settings.cooldown=$0;store.changedSettings()})){ForEach(Array(Set([5,15,30,60,300,store.settings.cooldown])).sorted(),id:\.self){Text("Every \($0) seconds").tag($0)}}
                HStack {Text("macOS permission: \(store.notificationStatus)").foregroundStyle(.secondary);Spacer();Button("Enable…"){store.requestNotifications()};Button("Send test"){store.testNotification()};Button("System settings…"){store.openNotificationSettings()}}
                if !store.notificationFeedback.isEmpty { Text(store.notificationFeedback).font(.system(size:11)).foregroundStyle(accent) }
                Text("Info notifications are silent. Critical rules add a Dock badge, but do not bypass Focus or macOS suppression while mirroring/sharing a display. Events retain the delivery observation; a visible banner cannot be confirmed.").font(.system(size:11)).foregroundStyle(.secondary)
            }.font(.system(size:12)).padding(22).card().disabled(store.rulesBusy || !store.rulesReady)
            VStack(alignment:.leading,spacing:18) {
                Text("Startup & menu bar").font(.headline)
                Toggle("Open mavka-maint at login",isOn:Binding(get:{store.loginEnabled},set:{store.setLogin($0)})).disabled(store.demo)
                if store.loginNeedsApproval {HStack {Text("macOS needs your approval for the login item.").foregroundStyle(.orange);Button("Open Login Items…"){SMAppService.openSystemSettingsLoginItems()}}}
                Toggle("Resume monitoring when the app opens",isOn:Binding(get:{store.settings.resumeOnLaunch},set:{store.settings.resumeOnLaunch=$0;store.changedSettings(localOnly:true)}))
                Text("Closing the window keeps monitoring in the menu bar. Pause stops reading logs; Quit stops the app and its watcher.").font(.system(size:11)).foregroundStyle(.secondary)
            }.font(.system(size:12)).padding(22).card()
            VStack(alignment:.leading,spacing:10) {
                Text("Private by design").font(.headline)
                Text("Matching runs locally without a model or network connection. Only new lines in your chosen folder are inspected. Symlinks, vault files, and known secret filenames are excluded. Settings and the latest 500 event summaries are saved privately on this Mac.").font(.system(size:12)).foregroundStyle(.secondary)
                Text("Polling can miss files created and removed between checks. Lines over 32 KiB or containing binary data are skipped. Existing history is never replayed.").font(.system(size:11)).foregroundStyle(.secondary)
            }.padding(22).card()
        }
    }
}
struct RulesFilePanel: View {
    @ObservedObject var store: AlertStore
    var body: some View {
        VStack(alignment:.leading,spacing:6) {
            Label("File configuration",systemImage:"doc.text").font(.system(size:12,weight:.semibold))
            Text(store.rulesPath).font(.system(size:10,design:.monospaced)).foregroundStyle(.secondary).textSelection(.enabled)
            Text(store.rulesFileStatus).font(.system(size:11)).foregroundStyle(store.rulesFileError == nil ? Color.secondary : Color.orange)
            if let error=store.rulesFileError { Text(error).font(.system(size:11)).foregroundStyle(.orange).textSelection(.enabled) }
        }.frame(maxWidth:.infinity,alignment:.leading).padding(14).card()
    }
}
struct LevelPill: View {
    let level: AlertLevel
    var body: some View {Text(level.title.uppercased()).font(.system(size:8,weight:.bold)).tracking(0.6).foregroundStyle(level.color).padding(.horizontal,7).padding(.vertical,4).background(level.color.opacity(0.10),in:Capsule())}
}
extension View {
    func card() -> some View {self.background(Color(nsColor:.controlBackgroundColor),in:RoundedRectangle(cornerRadius:12)).overlay(RoundedRectangle(cornerRadius:12).stroke(Color.primary.opacity(0.07)))}
}
