// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "CallosumDesktop",
    platforms: [.macOS("27.0")],
    products: [
        .executable(name: "CallosumDesktop", targets: ["CallosumDesktop"]),
        .library(name: "CallosumKit", targets: ["CallosumKit"]),
    ],
    targets: [
        .target(name: "CallosumKit"),
        // The app model and views, as a library so the model is testable.
        .target(name: "CallosumDesktopUI", dependencies: ["CallosumKit"]),
        .executableTarget(name: "CallosumDesktop", dependencies: ["CallosumDesktopUI"]),
        .testTarget(name: "CallosumKitTests", dependencies: ["CallosumKit"]),
        .testTarget(name: "CallosumDesktopUITests", dependencies: ["CallosumDesktopUI", "CallosumKit"]),
    ]
)
