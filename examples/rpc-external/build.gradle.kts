plugins {
    kotlin("jvm") version "2.2.21"
}

repositories {
    mavenCentral()
}

dependencies {
    implementation("org.springframework:spring-web:7.1.0")
}

kotlin.sourceSets.main {
    kotlin.srcDir("catalog")
}
