package pathutil

import "net/url"

// FileURI is a compile-only TDD scaffold for the shared file-URI builder.
func FileURI(_ string, _ url.Values) string { return "" }

// FileURIPath is a compile-only TDD scaffold for decoding a file-URI path.
func FileURIPath(_ string) string { return "" }

func stripFileURIDrivePrefix(_ string) string { return "" }
