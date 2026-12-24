package telegrambot

import _ "embed"

// loaderSticker is a 512x512 VP9 WebM sticker with alpha channel, 30 fps,
// 1.2 s loop and no audio, generated from the Avari Keys v2.0 brand mark.
//
//go:embed assets/avari-loader.webm
var loaderSticker []byte
