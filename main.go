package main

import (
	"embed"

	"chzzk-dock/core/app"
)

//go:embed ui/* icon.ico docs/icon.png versioninfo.json
//go:embed ui/main-dock/index.html ui/overlay-settings/manager.html ui/stats-dock/index.html ui/mini-dock/index.html
var resources embed.FS

func main() {
	app.Run(resources)
}
