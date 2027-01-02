// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "Palette",
    targets: [
        .target(name: "Ink"),
        .target(name: "App", dependencies: ["Ink"]),
        .target(name: "Noise", dependencies: ["Ink"])
    ]
)
