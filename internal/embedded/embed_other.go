//go:build !(windows && amd64) && !(linux && amd64)

package embedded

var metaTubeArchive []byte

const metaTubeBinaryName = "metatube-server"
