plugins {
    kotlin("jvm") version "2.2.0"
}

group = "dev.sprout"
version = "0.1.0-SNAPSHOT"

repositories {
    mavenLocal()
    mavenCentral()
}

kotlin {
    jvmToolchain(17)
}

dependencies {
    // The certified Java Sprout engine. Kotlin calls this bytecode directly;
    // correctness is inherited wholesale from the Java conformance gate.
    // `api` so consumers see the Java types in our public signatures with one coordinate.
    api("dev.sprout:sprout:0.1.0-SNAPSHOT")

    // Coroutines — only for the optional `suspend` offload wrapper (Dispatchers.IO),
    // not for any concurrency in the engine itself.
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.9.0")

    testImplementation(kotlin("test"))
    testImplementation("org.junit.jupiter:junit-jupiter:5.12.2")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")

    // In-memory SQLite for the pass-through smoke test (test scope only).
    testImplementation("org.xerial:sqlite-jdbc:3.45.3.0")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.9.0")
}

tasks.withType<Test> {
    useJUnitPlatform()
}
