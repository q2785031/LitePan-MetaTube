//go:build linux && amd64

package outproxy

import _ "embed"

//go:embed bin/mihomo-linux-amd64.gz
var mihomoArchive []byte

const mihomoBinaryName = "mihomo"
