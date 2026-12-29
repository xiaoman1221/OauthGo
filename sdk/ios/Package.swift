// swift-tools-version:5.7
import PackageDescription

let package = Package(
    name: "OauthGoSDK",
    platforms: [.iOS(.v13)],
    products: [
        .library(name: "OauthGoSDK", targets: ["OauthGoSDK"])
    ],
    targets: [
        .target(name: "OauthGoSDK", path: "Sources/OauthGoSDK")
    ]
)
