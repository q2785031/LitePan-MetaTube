//go:build windows && amd64

package embedded

import _ "embed"

//go:embed bin/metatube-server-windows-amd64.zip
var metaTubeArchive []byte

const metaTubeBinaryName = "metatube-server.exe"
