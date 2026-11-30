//go:build linux && amd64

package embedded

import _ "embed"

//go:embed bin/metatube-server-linux-amd64.zip
var metaTubeArchive []byte

const metaTubeBinaryName = "metatube-server"
