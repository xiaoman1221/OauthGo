pluginManagement {
    repositories {
        gradlePluginPortal()
        mavenCentral()
        google() // AGP 插件标记托管在 Google Maven
        // 鸿蒙（CPF-KMP-CMP 工具链）构建时启用：
        // maven("https://maven.eazytec-cloud.com/nexus/repository/maven-releases/")
    }
}

dependencyResolutionManagement {
    repositories {
        mavenCentral()
        google()
        // maven("https://maven.eazytec-cloud.com/nexus/repository/maven-releases/")
    }
}

// 项目名 = Maven artifactId 基名：发布为 com.manjiuqi.oauthgo:core / core-android / core-iosarm64 …
rootProject.name = "core"
