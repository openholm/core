// Package version holds the core version.
package version

// Version is the core version, semver without "v". It always equals the release tag of openholm.com/core (tag v0.1.0
// is Version 0.1.0): set it in the commit that is tagged.
const Version = "0.1.10"

// AdminSDK is the version of the admin SDK the core's admin serves to module extensions (@openholm/admin-sdk), checked
// against a module's Requires["admin-sdk"] at start. On 0.x a minor is breaking: an additive change is a patch, a new
// React major or a changed contract a minor. admin/src/sdk/version.ts holds the same value.
const AdminSDK = "0.1.2"
