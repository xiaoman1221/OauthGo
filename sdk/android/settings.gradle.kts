pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
    }
}
rootProject.name = "OauthGoSDK"
include(":oauthgo")
include(":app")

// 本仓库开发时直接联动共享核心源码；外部接入方走 Maven（com.manjiuqi.oauthgo:core）
includeBuild("../core") {
    dependencySubstitution {
        substitute(module("com.manjiuqi.oauthgo:core")).using(project(":"))
    }
}
