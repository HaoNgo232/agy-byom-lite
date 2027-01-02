// Package brand embeds the BYOM Studio identity assets shared by the web UI,
// the favicon endpoint and the Windows tray/application icon.
package brand

import _ "embed"

// MarkSVG is the colour tile mark (ink tile, paper B, run-green lower bowl).
//
//go:embed byom-mark.svg
var MarkSVG []byte

// IconICO is the multi-resolution Windows icon rendered from MarkSVG.
//
//go:embed icon.ico
var IconICO []byte
