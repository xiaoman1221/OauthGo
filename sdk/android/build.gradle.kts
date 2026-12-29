plugins {
    // AGP 9.x 兼容 Gradle 9.9（AGP 8.x 依赖的 Gradle 内部 API 已在 9.6 移除）
    id("com.android.library") version "9.1.1" apply false
    id("com.android.application") version "9.1.1" apply false
    id("org.jetbrains.kotlin.android") version "2.2.20" apply false
}
