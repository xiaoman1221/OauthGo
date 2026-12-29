// swift-tools-version:5.7
import PackageDescription

let package = Package(
    name: "OauthGoSDK",
    platforms: [.iOS(.v13)],
    products: [
        .library(name: "OauthGoSDK", targets: ["OauthGoSDK"])
    ],
    targets: [
        // OauthGoCore.xcframework 由共享核心（sdk/core，KMP）构建产出：
        //   本地：./prepare.sh  CI：sdk-ios 工作流（macOS runner 执行 assembleXCFramework）
        .target(
            name: "OauthGoSDK",
            dependencies: [.target(name: "OauthGoCore")],
            path: "Sources/OauthGoSDK"
        ),
        .binaryTarget(name: "OauthGoCore", path: "OauthGoCore.xcframework"),
    ]
)
