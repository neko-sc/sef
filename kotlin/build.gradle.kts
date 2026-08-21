import com.vanniktech.maven.publish.JavadocJar
import com.vanniktech.maven.publish.KotlinJvm
import com.vanniktech.maven.publish.SourcesJar

plugins {
    kotlin("jvm") version "2.4.10"
    kotlin("plugin.serialization") version "2.4.10"
    kotlin("plugin.allopen") version "2.4.10"
    id("org.jetbrains.kotlinx.benchmark") version "0.4.17"
    id("com.vanniktech.maven.publish") version "0.37.0"
    id("com.diffplug.spotless") version "8.10.0"
    `java-library`
}

group = "sc.neko"
version = "0.1.0"

repositories {
    mavenCentral()
}

sourceSets {
    create("benchmark")
}

tasks.jar {
    from(rootProject.projectDir.resolve("../LICENSE")) {
        into("META-INF")
    }
}

kotlin {
    jvmToolchain(21)
    target {
        compilations.getByName("benchmark").associateWith(compilations.getByName("main"))
    }
}

allOpen {
    annotation("org.openjdk.jmh.annotations.State")
}

val ktlintEditorConfigOverrides = mapOf(
    "ktlint_standard_blank-line-between-when-conditions" to "disabled",
    "ktlint_standard_class-signature" to "disabled",
    "ktlint_standard_final-newline" to "disabled",
    "ktlint_standard_function-expression-body" to "disabled",
    "ktlint_standard_function-signature" to "disabled",
    "ktlint_standard_import-ordering" to "disabled",
    "ktlint_standard_no-blank-line-before-rbrace" to "disabled",
    "ktlint_standard_no-consecutive-blank-lines" to "disabled",
    "ktlint_standard_spacing-between-declarations-with-annotations" to "disabled",
    "ktlint_standard_statement-wrapping" to "disabled",
    "ktlint_standard_when-entry-bracing" to "disabled",
)

spotless {
    kotlin {
        target("**/*.kt")
        ktlint().editorConfigOverride(ktlintEditorConfigOverrides)
    }
    kotlinGradle {
        target("**/*.kts")
        ktlint().editorConfigOverride(ktlintEditorConfigOverrides)
    }
}

tasks.check {
    dependsOn(tasks.spotlessCheck)
}

dependencies {
    api("org.jetbrains.kotlinx:kotlinx-serialization-core:1.11.0")

    "benchmarkImplementation"("org.jetbrains.kotlinx:kotlinx-benchmark-runtime:0.4.17")
    "benchmarkImplementation"("org.jetbrains.kotlinx:kotlinx-serialization-json:1.11.0")

    testImplementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.11.0")
    testImplementation("org.junit.jupiter:junit-jupiter:5.14.4")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")
}

benchmark {
    targets {
        register("benchmark")
    }
    configurations {
        named("main") {
            warmups = 3
            iterations = 5
            iterationTime = 1
            iterationTimeUnit = "s"
        }
    }
}

mavenPublishing {
    configure(
        KotlinJvm(
            javadocJar = JavadocJar.Empty(),
            sourcesJar = SourcesJar.Sources(),
        ),
    )
    publishToMavenCentral(automaticRelease = true)
    coordinates("sc.neko", "sef", version.toString())
    pom {
        name.set("SEF for Kotlin/JVM")
        description.set("SEF Encoding Format for Kotlin/JVM — a deterministic binary serialization format")
        url.set("https://github.com/neko-sc/sef")
        licenses {
            license {
                name.set("MIT")
                url.set("https://opensource.org/license/mit")
            }
        }
        developers {
            developer {
                id.set("neko-sc")
                name.set("neko-sc")
            }
        }
        scm {
            url.set("https://github.com/neko-sc/sef")
            connection.set("scm:git:git://github.com/neko-sc/sef.git")
            developerConnection.set("scm:git:ssh://git@github.com/neko-sc/sef.git")
        }
    }
    if (providers.gradleProperty("signingInMemoryKey").isPresent) {
        signAllPublications()
    }
}

publishing {
    repositories {
        maven {
            name = "GitHubPackages"
            url = uri("https://maven.pkg.github.com/neko-sc/sef")
            credentials {
                username = System.getenv("GITHUB_ACTOR")
                password = System.getenv("GITHUB_TOKEN")
            }
        }
    }
}

tasks.named<org.jetbrains.kotlin.gradle.tasks.KotlinCompile>("compileKotlin") {
    compilerOptions {
        allWarningsAsErrors.set(true)
        freeCompilerArgs.add("-Xexplicit-api=strict")
    }
}

tasks.test {
    useJUnitPlatform()
    systemProperty(
        "sef.vectors",
        rootProject.projectDir.resolve("../tests/vectors.json").absolutePath,
    )
}
