plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}
android {
    namespace = "org.slopewatch.node"
    compileSdk = 36
    defaultConfig {
        applicationId = "org.slopewatch.node"
        minSdk = 26
        targetSdk = 36
        versionCode = System.getenv("GITHUB_RUN_NUMBER")?.toIntOrNull() ?: 1
        versionName = "0.6"
    }
    signingConfigs.getByName("debug") {
        System.getenv("SW_STORE")?.let {
            storeFile = file(it)
            storePassword = System.getenv("SW_PASSWORD")
            keyAlias = "slopewatch"
            keyPassword = storePassword
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    sourceSets.getByName("test").resources.srcDir("../../common/fixtures")
}
kotlin { compilerOptions.jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) }
dependencies {
    implementation("org.eclipse.paho:org.eclipse.paho.client.mqttv3:1.2.5")
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.json:json:20250517")
}
