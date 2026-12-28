package main

import (
	"embed"

	"chzzk-dock/internal/app"
)

//go:embed ui/* packaging/icon.ico docs/icon.png packaging/versioninfo.json
//go:embed ui/main-dock/index.html ui/overlay-settings/manager.html ui/stats-dock/index.html ui/mini-dock/index.html
var resources embed.FS

func main() {
	app.Run(resources)
}
