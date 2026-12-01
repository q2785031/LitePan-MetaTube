package embyapi

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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
		if data, e := os.ReadFile(base + ".nfo"); e == nil {
			var n movieNFO
			if xml.Unmarshal(data, &n) == nil {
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
	for _, cand := range []string{
		base + "-" + kind + ".jpg",
		base + "-" + kind + ".jpeg",
		base + "-" + kind + ".png",
		base + "." + kind + ".jpg",
		base + "." + kind + ".png",
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func parseFloat(s string) float64 {
	var v float64
	if _, err := fmt.Sscanf(s, "%f", &v); err != nil {
		return 0
	}
	return v
}
