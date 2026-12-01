package embyapi

import (
	"encoding/xml"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	serverID   = "litepan-emby-server"
	serverName = "LitePan"
	userID     = "00000000000000000000000000000001"
	rootViewID = "00000000000000000000000000000002"
	moviesID   = "00000000000000000000000000000003"
)

// movie 是一部 STRM 影片在 Emby 里的表示。
type movie struct {
	ID           string
	Title        string
	Year         string
	Plot         string
	Actors       []string
	Genres       []string
	Rating       float64
	FilePath     string // .strm 文件路径
	PlayURL      string // .strm 第一行播放地址
	PosterPath   string
	BackdropPath string
	AddedAt      time.Time
}

type movieNFO struct {
	XMLName   xml.Name
	Title     string        `xml:"title"`
	Year      string        `xml:"year,omitempty"`
	Plot      string        `xml:"plot,omitempty"`
	Actors    []nfoActor    `xml:"actor,omitempty"`
	Genres    []string      `xml:"genre,omitempty"`
	Rating    string        `xml:"rating,omitempty"`
	UniqueIDs []nfoUniqueID `xml:"uniqueid,omitempty"`
}

type nfoActor struct {
	Name string `xml:"name"`
	Role string `xml:"role,omitempty"`
}

type nfoUniqueID struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

// library 缓存扫描结果，文件变更后按需刷新。
type library struct {
	mu       sync.RWMutex
	root     string
	movies   []movie
	byID     map[string]int
	actors   map[string]string // stableID("person:"+name) -> 演员名，供演员头像反查
	loaded   bool
	lastScan time.Time
}

func newLibrary(root string) *library {
	return &library{root: root, byID: make(map[string]int), actors: make(map[string]string)}
}

// personID 生成演员的 Emby 项 ID（32 位十六进制，与 stableID 兼容）。
func personID(name string) string {
	return stableID("person:" + name)
}

func stableID(name string) string {
	// Emby item id 要求 32 位十六进制且每个条目唯一。
	// 注意：uint64 只有 8 字节，不能用同一个 h 循环 16 次填充——那样后 8 字节
	// 全是 0（或同一个固定常量异或值），导致所有 id 尾部相同、客户端判定为
	// 重复/无效媒体项，表现为反复拉列表却不加载海报。
	// 正确做法：用两个不同种子各算一个 FNV-1a 64 位散列，拼成 16 字节。
	const offset = 14695981039346656037
	const prime = 1099511628211
	hash := func(seed uint64) uint64 {
		h := seed
		for i := 0; i < len(name); i++ {
			h ^= uint64(name[i])
			h *= prime
		}
		return h
	}
	hi := hash(offset)                      // 前 8 字节
	lo := hash(offset ^ 0x9e3779b97f4a7c15) // 后 8 字节，独立种子
	const digits = "0123456789abcdef"
	b := [32]byte{}
	for i := 0; i < 16; i++ {
		var v uint64
		if i < 8 {
			v = hi & 0xff
			hi >>= 8
		} else {
			v = lo & 0xff
			lo >>= 8
		}
		b[i*2] = digits[v>>4]
		b[i*2+1] = digits[v&0x0f]
	}
	return string(b[:])
}

func titleFromFilename(name string) string {
	s := strings.TrimSuffix(name, ".strm")
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, ".", " ")
	return strings.TrimSpace(s)
}

func sortMovies(m []movie) {
	sort.Slice(m, func(i, j int) bool {
		return m[i].Title < m[j].Title
	})
}
