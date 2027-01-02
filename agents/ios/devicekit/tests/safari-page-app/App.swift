import SafariServices
import SwiftUI

struct SafariPage: UIViewControllerRepresentable {
    // the runner under test serves this page itself, so the tests need no network
    let url = URL(string: "http://localhost:12004/health")!

    func makeUIViewController(context: Context) -> SFSafariViewController {
        SFSafariViewController(url: url)
    }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

@main
struct SafariPageApp: App {
    var body: some Scene {
        WindowGroup { SafariPage().ignoresSafeArea() }
    }
}
