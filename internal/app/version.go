package app

// releaseVersion is the release version of this build, without a leading v:
// the application's only source of it. The part before the pre-release
// separator must match the version mygo.json carries, which the packaged
// bundle's CFBundleShortVersionString comes from — a test pins the match,
// and scripts/release-zip.sh reads this constant for the version it
// packages, refusing any --version that differs.
const releaseVersion = "0.2.0-alpha.6"
