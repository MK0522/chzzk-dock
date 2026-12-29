package main

import (
	"embed"

	"chzzk-dock/internal/app"
)

//go:embed ui/* packaging/icon.ico docs/icon.png packaging/versioninfo.json
var resources embed.FS

func main() {
	app.Run(resources)
}
