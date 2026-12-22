package web

import "embed"

//go:embed index.html style.css app.js wd-logo.png
var Assets embed.FS
