// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "CallosumDesktop",
    platforms: [.macOS("27.0")],
    products: [
        .executable(name: "CallosumDesktop", targets: ["CallosumDesktop"]),
        .library(name: "CallosumKit", targets: ["CallosumKit"]),
    ],
    // Built from a pinned revision by scripts/build-bot-mascot.sh (mise run desktop:mascot).
    dependencies: [
        .package(path: ".vendor/bot-mascot"),
        .package(url: "https://github.com/lukilabs/beautiful-mermaid-swift", exact: "1.0.4"),
    ],
    targets: [
        .target(name: "CallosumKit"),
        // The app model and views, as a library so the model is testable.
        .target(name: "CallosumDesktopUI", dependencies: [
            .product(name: "BeautifulMermaid", package: "beautiful-mermaid-swift"),
            "CallosumKit", .product(name: "BotMascot", package: "bot-mascot"),
        ]),
        .executableTarget(name: "CallosumDesktop", dependencies: ["CallosumDesktopUI", "CallosumKit"]),
        .testTarget(name: "CallosumKitTests", dependencies: ["CallosumKit"]),
        .testTarget(name: "CallosumDesktopUITests", dependencies: ["CallosumDesktopUI", "CallosumKit"]),
    ]
)
