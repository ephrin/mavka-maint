import AppKit
import SwiftUI
import UserNotifications
import ServiceManagement

@MainActor final class AppDelegate: NSObject, NSApplicationDelegate {
    var window: NSWindow!
    var statusItem: NSStatusItem!
    var store: AlertStore!
    func applicationDidFinishLaunching(_ notification: Notification) {
        let siblings = NSRunningApplication.runningApplications(withBundleIdentifier:appID).filter{$0.processIdentifier != ProcessInfo.processInfo.processIdentifier}
        if let other = siblings.first {other.activate(options:[.activateAllWindows,.activateIgnoringOtherApps]);NSApp.terminate(nil);return}
        store = AlertStore(demo:CommandLine.arguments.contains("--demo"))
        let menu = NSMenu()
        let application = NSMenuItem();let appMenu = NSMenu()
        appMenu.addItem(withTitle:"About mavka-maint",action:#selector(about),keyEquivalent:"").target=self
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle:"Settings…",action:#selector(settings),keyEquivalent:",").target=self
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle:"Hide mavka-maint",action:#selector(NSApplication.hide(_:)),keyEquivalent:"h")
        appMenu.addItem(withTitle:"Quit mavka-maint",action:#selector(NSApplication.terminate(_:)),keyEquivalent:"q")
        application.submenu=appMenu;menu.addItem(application)
        let file=NSMenuItem();let fileMenu=NSMenu(title:"File")
        fileMenu.addItem(withTitle:"Open events",action:#selector(show),keyEquivalent:"0").target=self
        fileMenu.addItem(withTitle:"Close Window",action:#selector(NSWindow.performClose(_:)),keyEquivalent:"w")
        file.submenu=fileMenu;menu.addItem(file)
        let edit=NSMenuItem();let editMenu=NSMenu(title:"Edit")
        editMenu.addItem(withTitle:"Undo",action:Selector(("undo:")),keyEquivalent:"z")
        editMenu.addItem(withTitle:"Cut",action:#selector(NSText.cut(_:)),keyEquivalent:"x")
        editMenu.addItem(withTitle:"Copy",action:#selector(NSText.copy(_:)),keyEquivalent:"c")
        editMenu.addItem(withTitle:"Paste",action:#selector(NSText.paste(_:)),keyEquivalent:"v")
        editMenu.addItem(withTitle:"Select All",action:#selector(NSText.selectAll(_:)),keyEquivalent:"a")
        edit.submenu=editMenu;menu.addItem(edit);NSApp.mainMenu=menu
        window=NSWindow(contentRect:NSRect(x:0,y:0,width:1080,height:790),styleMask:[.titled,.closable,.miniaturizable,.resizable],backing:.buffered,defer:false)
        window.title="mavka-maint — Events";window.minSize=NSSize(width:980,height:680)
        window.contentView=NSHostingView(rootView:MainView(store:store));window.isReleasedWhenClosed=false
        window.center();window.setFrameAutosaveName("MavkaAlertsWindow")
        statusItem=NSStatusBar.system.statusItem(withLength:NSStatusItem.squareLength)
        store.statusChanged={ [weak self] in self?.updateStatusMenu() }
        updateStatusMenu();show()
        if store.demo || store.settings.resumeOnLaunch {store.start()}
    }
    func updateStatusMenu() {
        guard let store,let statusItem else {return}
        if let image=NSImage(systemSymbolName:store.running ? "shield.lefthalf.filled" : "shield",accessibilityDescription:"mavka-maint: \(store.phase)") {image.isTemplate=true;statusItem.button?.image=image}
        statusItem.button?.toolTip="mavka-maint • \(store.phase)"
        let menu=NSMenu()
        let status=menu.addItem(withTitle:"mavka-maint · \(store.phase)",action:nil,keyEquivalent:"");status.isEnabled=false
        menu.addItem(.separator())
        menu.addItem(withTitle:"Open events",action:#selector(show),keyEquivalent:"").target=self
        menu.addItem(withTitle:store.running ? "Pause monitoring" : "Start monitoring",action:#selector(toggle),keyEquivalent:"").target=self
        menu.addItem(withTitle:"Rules…",action:#selector(rules),keyEquivalent:"").target=self
        menu.addItem(withTitle:"Send test notification",action:#selector(test),keyEquivalent:"").target=self
        menu.addItem(.separator())
        menu.addItem(withTitle:"Quit mavka-maint",action:#selector(NSApplication.terminate(_:)),keyEquivalent:"q")
        statusItem.menu=menu
    }
    private func presentWindow() {window?.makeKeyAndOrderFront(nil);NSApp.activate(ignoringOtherApps:true)}
    @objc func show() {store?.selection="Events";presentWindow()}
    @objc func settings() {store.selection="Settings";store.refreshNotifications();store.refreshLogin();presentWindow()}
    @objc func rules() {store.selection="Rules";presentWindow()}
    @objc func toggle() {store.running ? store.stop() : store.start()}
    @objc func test() {store.testNotification()}
    @objc func about() {NSApp.orderFrontStandardAboutPanel(options:[.applicationName:appTitle,.applicationVersion:Bundle.main.object(forInfoDictionaryKey:"CFBundleShortVersionString") as? String ?? "",.credits:NSAttributedString(string:"Local log matching and notifications.\nNo model, cloud service, or raw log history.")])}
    func applicationShouldTerminateAfterLastWindowClosed(_ sender:NSApplication)->Bool {false}
    func applicationShouldHandleReopen(_ sender:NSApplication,hasVisibleWindows flag:Bool)->Bool {show();return true}
    func applicationDidBecomeActive(_ notification:Notification) {store?.refreshNotifications();store?.refreshLogin()}
    func applicationShouldTerminate(_ sender:NSApplication) -> NSApplication.TerminateReply {
        guard let store, store.pendingHistoryWrites else { return .terminateNow }
        store.stop()
        let deadline = Date().addingTimeInterval(7)
        Timer.scheduledTimer(withTimeInterval:0.1,repeats:true) { timer in
            MainActor.assumeIsolated {
                if !store.pendingHistoryWrites || Date() >= deadline {
                    timer.invalidate(); sender.reply(toApplicationShouldTerminate:true)
                }
            }
        }
        return .terminateLater
    }
    func applicationWillTerminate(_ notification:Notification) {store?.shutdown()}
}

if CommandLine.arguments.contains("--unregister-login") {
    do {
        if SMAppService.mainApp.status != .notRegistered { try SMAppService.mainApp.unregister() }
        exit(0)
    } catch {
        fputs("mavka-maint: could not unregister its login item: \(error.localizedDescription)\n", stderr)
        exit(1)
    }
}
signal(SIGPIPE, SIG_IGN)
umask(0o077)
MainActor.assumeIsolated {
    let app=NSApplication.shared
    let delegate=AppDelegate()
    app.delegate=delegate
    app.setActivationPolicy(.regular)
    app.run()
}
