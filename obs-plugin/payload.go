//go:build obsplugin

package obsplugin

import _ "embed"

//go:embed build/plugin/Release/chzzk-dock.dll
var DLL []byte
