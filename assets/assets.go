// Package assets embeds static files shipped inside the binary.
package assets

import _ "embed"

// Icon is the 512x512 application icon.
//
//go:embed icon.png
var Icon []byte
