package embyapi

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// refresh 扫描 root 下所有 .strm 文件，配对同名 .nfo 与 -poster.jpg/-fanart.jpg。
func (l *library) refresh(force bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !force && l.loaded && time.Since(l.lastScan) < 30*time.Second {
		return
	}
	movies := make([]movie, 0, 32)
	_ = filepath.WalkDir(l.root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(p), ".strm") {
			return nil
		}
		m := movie{
			ID:       stableID(strings.ToLower(strings.ReplaceAll(p, "\\", "/"))),
			FilePath: p,
			AddedAt:  time.Now(),
		}
		if st, e := os.Stat(p); e == nil {
			m.AddedAt = st.ModTime()
		}
		m.PlayURL = readFirstLine(p)
		base := strings.TrimSuffix(p, filepath.Ext(p))
		m.PosterPath = findImage(base, "poster")
		m.BackdropPath = findImage(base, "fanart")
		// 刮削器在派生文件名超长时会写成"截断+短哈希"的 stem，NFO 与海报都要
		// 同时兼容原名与短名，否则 Emby 客户端拿不到 ImageTags.Primary（封面空白）。
		var n movieNFO
		nfoFound := false
		for _, stem := range stemCandidates(base, ".nfo") {
			data, e := os.ReadFile(stem + ".nfo")
			if e != nil || xml.Unmarshal(data, &n) != nil {
				continue
			}
			nfoFound = true
			break
		}
		if nfoFound {
			if strings.TrimSpace(n.Title) != "" {
				m.Title = strings.TrimSpace(n.Title)
			}
			m.Year = strings.TrimSpace(n.Year)
			m.Plot = strings.TrimSpace(n.Plot)
			m.Genres = n.Genres
			if r := strings.TrimSpace(n.Rating); r != "" {
				m.Rating = parseFloat(r)
			}
			for _, a := range n.Actors {
				if name := strings.TrimSpace(a.Name); name != "" {
					m.Actors = append(m.Actors, name)
				}
			}
		}
		if m.Title == "" {
			m.Title = titleFromFilename(filepath.Base(p))
		}
		movies = append(movies, m)
		return nil
	})
	sortMovies(movies)
	l.movies = movies
	l.byID = make(map[string]int, len(movies))
	l.actors = make(map[string]string)
	for i, m := range movies {
		l.byID[m.ID] = i
		for _, a := range m.Actors {
			if a != "" {
				l.actors[personID(a)] = a
			}
		}
	}
	l.loaded = true
	l.lastScan = time.Now()
}

func readFirstLine(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	if s.Scan() {
		return strings.TrimSpace(s.Text())
	}
	return ""
}

func findImage(base, kind string) string {
	suffix := "-" + kind + ".jpg"
	for _, stem := range stemCandidates(base, suffix) {
		candidates := []string{
			stem + "-" + kind + ".jpg",
			stem + "-" + kind + ".jpeg",
			stem + "-" + kind + ".png",
			stem + "." + kind + ".jpg",
			stem + "." + kind + ".png",
		}
		// 刮削器兼容读取过 stem+".jpg"，海报也可能以这种名字落盘。
		if kind == "poster" {
			candidates = append(candidates, stem+".jpg")
		}
		for _, cand := range candidates {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}

	// 目录型影片（多文件组）：刮削器把海报写在影片所在目录的 poster.jpg /
	// folder.jpg / cover.jpg，而不是平铺的 xxx-poster.jpg。Emby 层此前只认
	// 平铺名，导致这类影片 ImageTags.Primary 为空、客户端封面空白。
	dir := filepath.Dir(base)
	var dirNames []string
	if kind == "poster" {
		dirNames = []string{"poster.jpg", "poster.jpeg", "poster.png", "folder.jpg", "cover.jpg"}
	} else {
		dirNames = []string{"fanart.jpg", "fanart.png", "backdrop.jpg", "backdrop.png", "background.jpg", "background.png"}
	}
	for _, name := range dirNames {
		cand := filepath.Join(dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	// 少数库结构把派生文件放在与 strm 同名的子目录里。
	for _, name := range dirNames {
		cand := filepath.Join(base, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

// 与 strmscrape/safe_name.go 保持一致：Linux 单文件名 255 字节上限，
// 派生文件超长时刮削器会截断 stem 并追加基于完整 stem 的 8 位哈希。
const (
	maxDerivedNameBytes = 250
	safeDerivedStemKeep = 170
)

func stemCandidates(stem, suffix string) []string {
	out := []string{stem}
	if len(stem)+len(suffix) <= maxDerivedNameBytes {
		return out
	}
	sum := sha1.Sum([]byte(stem))
	hash := hex.EncodeToString(sum[:4])
	kept := []byte(stem)
	if len(kept) > safeDerivedStemKeep {
		kept = kept[:safeDerivedStemKeep]
	}
	short := string(kept)
	for len(short) > 0 && !utf8.ValidString(short) {
		short = short[:len(short)-1]
	}
	candidate := strings.TrimRight(short, " .") + "-" + hash
	if candidate != stem {
		out = append(out, candidate)
	}
	return out
}

func parseFloat(s string) float64 {
	var v float64
	if _, err := fmt.Sscanf(s, "%f", &v); err != nil {
		return 0
	}
	return v
}
