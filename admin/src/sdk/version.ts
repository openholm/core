// The admin SDK version this admin serves to module extensions. It equals version.AdminSDK of the Go core and the
// version of sdk/package.json (a Go test compares them). On 0.x a minor is breaking: an additive change is a patch.
export const SDK_VERSION = "0.1.1";

// "0.1" of "0.1.1": what an extension is stamped with and what the loader compares.
export const SDK_LINE = SDK_VERSION.split(".").slice(0, 2).join(".");
