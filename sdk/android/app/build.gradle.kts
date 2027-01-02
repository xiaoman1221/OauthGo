plugins {
    id("com.android.application")
    // AGP 9 起内置 Kotlin 支持，不再需要 org.jetbrains.kotlin.android
}

android {
    namespace = "com.manjiuqi.oauthgo.demo"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.manjiuqi.oauthgo.demo"
        minSdk = 24
        targetSdk = 36
        versionCode = 1
        versionName = "1.10.1"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

dependencies {
    implementation(project(":oauthgo"))
    implementation("androidx.appcompat:appcompat:1.7.0")
    implementation("androidx.core:core-ktx:1.13.1")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.8.1")
}
