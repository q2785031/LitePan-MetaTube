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
	loaded   bool
	lastScan time.Time
}

func newLibrary(root string) *library {
	return &library{root: root, byID: make(map[string]int)}
}

func stableID(name string) string {
	// Emby item id 要求 32 位十六进制；用文件名做 FNV-1a 散列生成稳定 id。
	const offset = 14695981039346656037
	const prime = 1099511628211
	var h uint64 = offset
	for i := 0; i < len(name); i++ {
		h ^= uint64(name[i])
		h *= prime
	}
	const digits = "0123456789abcdef"
	b := [32]byte{}
	for i := 0; i < 16; i++ {
		v := h & 0xff
		b[i*2] = digits[v>>4]
		b[i*2+1] = digits[v&0x0f]
		h = h >> 8
		if i == 7 {
			h = h ^ 0x9e3779b97f4a7c15
		}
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
