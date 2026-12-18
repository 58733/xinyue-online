plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.firewick.xinyuelauncher"
    compileSdk = 34

    defaultConfig {
        // 独立包名，不影响原版 com.firewick.p42
        applicationId = "com.firewick.xinyuelauncher"
        minSdk = 24
        targetSdk = 34
        versionCode = 1
        versionName = "1.5.300-1"

        // 唯一写死的引导域名：启动先访问 /bootstrap 拿运行时配置。
        // 其余服务端地址/CDN/开关全部由后台下发，改后台即生效，无需重装 APK。
        buildConfigField("String", "BOOTSTRAP_URL", "\"https://xinyue-server-production.up.railway.app\"")
        // 以下三项仅为离线回退默认，正常会被 bootstrap 覆盖
        buildConfigField("String", "SERVER_BASE", "\"https://xinyue-server-production.up.railway.app\"")
        buildConfigField("String", "ASSET_CDN_BASE", "\"https://xinyue-server-production.up.railway.app/assets\"")
        buildConfigField("String", "GAME_PACKAGE", "\"com.firewick.p42offline\"")
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions {
        jvmTarget = "17"
    }
    buildFeatures {
        buildConfig = true
    }
}

dependencies {
    implementation("androidx.appcompat:appcompat:1.7.0")
    implementation("com.google.android.material:material:1.12.0")
    implementation("androidx.constraintlayout:constraintlayout:2.1.4")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.8.1")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.4")
}
