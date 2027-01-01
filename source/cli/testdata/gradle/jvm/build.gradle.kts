plugins {
    kotlin("jvm") version "2.2.21"
    id("org.jetbrains.kotlinx.kover") version "0.9.11"
}

dependencies {
    testImplementation(kotlin("test"))
}

tasks.test {
    useJUnitPlatform()
}

// lydite's advisory check reads gradle.lockfile; `./gradlew dependencies
// --write-locks` rewrites it.
dependencyLocking {
    lockAllConfigurations()
}
