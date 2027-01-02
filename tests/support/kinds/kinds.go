// Package kinds lists the settings changes a caller may ask for. The test of
// the requests holds the list to the changes the module makes.
package kinds

// Settings is every kind, before admission.
var Settings = []string{
	"access",
	"add",
	"beginCredential",
	"bind",
	"check",
	"clearCodexHost",
	"clearCodexRoute",
	"claude",
	"commands",
	"completeCredential",
	"drift",
	"exclude",
	"general",
	"history",
	"journey",
	"keep",
	"observeChatGpt",
	"observeRuntime",
	"policy",
	"publishStop",
	"recordCredential",
	"releaseCredential",
	"remove",
	"rename",
	"selectApp",
	"selectClient",
	"selectTunnel",
	"uncertain",
	"verify",
	"visitStep",
}
