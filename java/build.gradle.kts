plugins {
    `java-library`
    `maven-publish`
}

group = "dev.sprout"
version = "0.1.0-SNAPSHOT"

java {
    toolchain {
        languageVersion = JavaLanguageVersion.of(17)
    }
    withSourcesJar()
    withJavadocJar()
}

repositories {
    mavenCentral()
}

dependencies {
    // Core — only JDBC and YAML parsing
    implementation("com.fasterxml.jackson.core:jackson-databind:2.19.0")
    implementation("com.fasterxml.jackson.dataformat:jackson-dataformat-yaml:2.19.0")
    compileOnly("org.slf4j:slf4j-api:2.0.17")

    // Test
    testImplementation("org.junit.jupiter:junit-jupiter:5.12.2")
    testImplementation("org.assertj:assertj-core:3.27.3")
    testImplementation("org.slf4j:slf4j-api:2.0.17")
    testRuntimeOnly("ch.qos.logback:logback-classic:1.5.18")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")

    // Test with real databases
    testImplementation("org.testcontainers:postgresql:1.21.0")
    testImplementation("org.testcontainers:cockroachdb:1.21.0")
    testImplementation("org.testcontainers:junit-jupiter:1.21.0")
    testImplementation("org.postgresql:postgresql:42.7.5")
    testImplementation("com.mysql:mysql-connector-j:9.3.0")
    testImplementation("com.h2database:h2:2.3.232")

    // Conformance harness target: in-memory SQLite (test-scope only, not a runtime dep).
    testImplementation("org.xerial:sqlite-jdbc:3.45.3.0")
}

tasks.withType<Test> {
    useJUnitPlatform()
}

publishing {
    publications {
        create<MavenPublication>("maven") {
            from(components["java"])

            pom {
                name = "Sprout"
                description = "Declarative YAML database seeding for any JDBC database"
                url = "https://github.com/bdwheeler/sprout"
                licenses {
                    license {
                        name = "Apache License 2.0"
                        url = "https://www.apache.org/licenses/LICENSE-2.0"
                    }
                }
                developers {
                    developer {
                        id = "bdwheeler"
                        name = "Brian Wheeler"
                    }
                }
                scm {
                    url = "https://github.com/bdwheeler/sprout"
                }
            }
        }
    }
}
