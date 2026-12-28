// Every connector root is a direct child of this directory, where the Go backend
// makes it. The constant has its own file so that the loader's test can stand in
// Linux's shared temporary directory; the application never does.
export const connectorParent = "/private/tmp";
