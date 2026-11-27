import SwiftUI
import WebKit
import AppKit

final class EngineController: ObservableObject {
    @Published var url: URL?
    @Published var error: String?
    private var process: Process?
    private var pipe: Pipe?
    private var buffer = Data()
    private var observer: NSObjectProtocol?
    init() {
        observer = NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification, object: nil, queue: .main) { [weak self] _ in self?.stop() }
        start()
    }
    deinit { if let observer { NotificationCenter.default.removeObserver(observer) }; stop() }
    func start() {
        guard process == nil else { return }
        error = nil; buffer = Data()
        guard let binary = Bundle.main.url(forAuxiliaryExecutable: "chaoslab") else { error = "Engine executable is missing."; return }
        let p = Process(); let output = Pipe()
        p.executableURL = binary; p.arguments = ["serve", "--port", "0"]
        p.standardOutput = output; p.standardError = output
        process = p; pipe = output
        output.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            if data.isEmpty { handle.readabilityHandler = nil; return }
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.buffer.append(data)
                if let line = String(data: self.buffer, encoding: .utf8)?.split(separator: "\n").first,
                   let u = URL(string: String(line)), u.scheme == "http", u.host == "127.0.0.1", u.port != nil {
                    self.url = u
                }
            }
        }
        p.terminationHandler = { [weak self] p in DispatchQueue.main.async { [weak self] in
            guard let self, self.process === p else { return }
            self.process = nil; self.url = nil
            self.error = String(data: self.buffer, encoding: .utf8) ?? "Engine exited."
        }}
        do { try p.run() } catch { self.process = nil; self.error = error.localizedDescription }
    }
    func stop() { pipe?.fileHandleForReading.readabilityHandler = nil; if let p = process, p.isRunning { p.terminate() }; process = nil }
}
struct LocalWebView: NSViewRepresentable {
    let url: URL
    func makeCoordinator() -> Coordinator { Coordinator(url: url) }
    func makeNSView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration(); config.websiteDataStore = .nonPersistent()
        let web = WKWebView(frame: .zero, configuration: config); web.navigationDelegate = context.coordinator; web.uiDelegate = context.coordinator; web.load(URLRequest(url: url)); return web
    }
    func updateNSView(_ web: WKWebView, context: Context) { if web.url == nil { web.load(URLRequest(url: url)) } }
    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate {
        let url: URL
        init(url: URL) { self.url = url }
        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            if navigationAction.shouldPerformDownload { decisionHandler(.download); return }
            guard let target = navigationAction.request.url else { decisionHandler(.cancel); return }
            decisionHandler(target.host == url.host && target.port == url.port && target.scheme == url.scheme ? .allow : .cancel)
        }
        func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
            let alert = NSAlert(); alert.messageText = message; alert.addButton(withTitle: "Continue"); alert.addButton(withTitle: "Cancel"); completionHandler(alert.runModal() == .alertFirstButtonReturn)
        }
        func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) { download.delegate = self }
        func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) { download.delegate = self }
    }
}
extension LocalWebView.Coordinator: WKDownloadDelegate {
    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let panel = NSSavePanel(); panel.nameFieldStringValue = suggestedFilename; completionHandler(panel.runModal() == .OK ? panel.url : nil)
    }
}
@main struct ChaosLabApp: App {
    @StateObject private var engine = EngineController()
    var body: some Scene { WindowGroup("ChaosLab") {
        Group { if let url = engine.url { LocalWebView(url: url).id(url) } else if let error = engine.error { VStack(spacing: 18) { Text("Engine unavailable").font(.title); Text(error).textSelection(.enabled); Button("Retry") { engine.start() } }.padding(40) } else { VStack(spacing: 16) { ProgressView(); Text("Starting ChaosLab…") } } }.frame(minWidth: 900, minHeight: 630)
    }.defaultSize(width: 1250, height: 820) }
}
