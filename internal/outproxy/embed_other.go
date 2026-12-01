//go:build !linux || !amd64

package outproxy

const mihomoBinaryName = "mihomo"

// 非 linux/amd64 平台不内嵌二进制，留空以便包可正常编译。
var mihomoArchive []byte
