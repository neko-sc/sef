# Repository publishing configuration

## Required secrets

Configure these Actions secrets in the GitHub repository settings:

- `NPM_TOKEN`: npmjs automation token with publish rights for the `@neko-sc` scope.
- `MAVEN_CENTRAL_USERNAME`: Central Portal user token username from the account settings at [central.sonatype.com](https://central.sonatype.com/).
- `MAVEN_CENTRAL_PASSWORD`: Central Portal user token password from the same account settings.
- `SIGNING_KEY`: ASCII-armored GPG private key, exported with `gpg --export-secret-keys --armor <id>`.
- `SIGNING_KEY_PASSWORD`: password for the GPG private key.

## Release tags

Use component-specific semantic version tags:

- Go: `go/vX.Y.Z`
- TypeScript: `ts/vX.Y.Z`
- Kotlin: `kotlin/vX.Y.Z`

Go needs no publish workflow. Pushing a Go tag makes that module version available through the Go module proxy.

The TypeScript and Kotlin publish workflows verify that the version in the tag exactly matches the version in the component manifest before publishing. A mismatch fails the workflow without publishing artifacts.
