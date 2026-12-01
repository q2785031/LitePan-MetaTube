package embyapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"litepan/internal/domain"
	"litepan/pkg/security"
)

const (
	configAdminUsername = "admin_username"
	configAdminPassword = "admin_password"
	defaultAdminUser    = "admin"
)

// Server 是一个精简的 Emby 兼容 HTTP 服务，供爆米花等客户端读取 STRM 海报墙。
type Server struct {
	log     *slog.Logger
	configs domain.ConfigRepository
	lib     *library
	token   string
	// actorImages 缓存演员头像：key=演员名，value=*actorImage（JPEG 字节）。
	// 演员头像来自 MetaTube 在线搜索，较慢，缓存避免详情页反复请求。
	actorImages sync.Map
}

type actorImage struct {
	data []byte
	ok   bool // true 表示成功取到图，false 表示确实无头像（也缓存，避免反复搜索）
}

func New(configs domain.ConfigRepository, strmDir string, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		log:     log,
		configs: configs,
		lib:     newLibrary(strmDir),
		token:   stableID("litepan-emby-access-token"),
	}
}

// statusRecorder 记录响应状态码，便于排查客户端连接问题。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	if sr.status == 0 {
		sr.status = http.StatusOK
	}
	return sr.ResponseWriter.Write(b)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rec := &statusRecorder{ResponseWriter: w}
	defer func() {
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		s.log.Info("emby request", "method", r.Method, "path", r.URL.Path,
			"query", r.URL.RawQuery, "status", status,
			"ua", r.UserAgent(),
			"hasToken", r.Header.Get("X-Emby-Token") != "" || r.Header.Get("X-Emby-Authorization") != "" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("api_key") != "")
	}()
	w = rec
	s.lib.refresh(false)
	path := strings.TrimPrefix(r.URL.Path, "/emby")
	// 兼容部分客户端拼接出 /emby/emby/... 的情况
	for strings.HasPrefix(path, "/emby") {
		path = strings.TrimPrefix(path, "/emby")
	}
	path = strings.TrimPrefix(path, "/")

	// 无需认证的探测接口
	if strings.EqualFold(path, "System/Info/Public") || strings.EqualFold(path, "System/Info") {
		s.writeJSON(w, http.StatusOK, s.publicInfo())
		return
	}
	if strings.EqualFold(path, "Users/AuthenticateByName") && r.Method == http.MethodPost {
		s.authenticate(w, r)
		return
	}
	if strings.EqualFold(path, "web/index.html") || path == "" {
		s.writeJSON(w, http.StatusOK, s.publicInfo())
		return
	}

	// 图片与视频流属于只读媒体读取，很多客户端请求时不带 token，放行避免海报/播放失败。
	publicMedia := strings.Contains(path, "/Images/") ||
		(strings.HasPrefix(path, "Videos/") && (strings.Contains(path, "/stream") || strings.Contains(path, "/original")))

	// 所有 GET 查询均为只读，放行无 token 请求：部分客户端（如爆米花）在某些时机
	// 不携带 token，若返回 401 会被判定为服务断开/连接错误。写操作仍需 token。
	readOnly := r.Method == http.MethodGet ||
		strings.EqualFold(path, "Users/Query") || strings.EqualFold(path, "Items/Query") ||
		strings.HasSuffix(path, "/Items/Query")

	if !publicMedia && !readOnly && !s.authorized(r) {
		s.writeJSON(w, http.StatusUnauthorized, map[string]any{"Message": "Unauthorized"})
		return
	}

	switch {
	case strings.HasPrefix(path, "Users/"):
		userRest := strings.TrimPrefix(path, "Users/")
		switch {
		case strings.HasSuffix(userRest, "/Views"):
			s.handleViews(w, r)
		case strings.HasSuffix(userRest, "/Items/Resume"),
			strings.HasSuffix(userRest, "/Items/Latest"):
			// Resume/Latest 等返回空列表，不能回退到 item 详情（会 404）
			s.writeJSON(w, http.StatusOK, map[string]any{"Items": []any{}, "TotalRecordCount": 0})
		case strings.HasSuffix(userRest, "/Items"):
			// /Users/{id}/Items —— 影片列表
			s.handleItems(w, r)
		case strings.Contains(userRest, "/Items/") && !strings.HasSuffix(userRest, "/Items/Resume") && !strings.HasSuffix(userRest, "/Items/Latest"):
			// /Users/{id}/Items/{itemId} —— 单影片详情。
			// 爆米花进详情页时请求此接口（如 ?Fields=ShareLevel），期望根级是带 Name 的影片对象；
			// 之前落到 default 返回空列表，导致 EmbyItemDetailResponse 解析失败、播放按钮报“连接错误”。
			s.handleItem(w, "Items/"+userRest[strings.LastIndex(userRest, "/")+1:])
		case !strings.Contains(userRest, "/"):
			// /Users/{id} —— 用户详情，爆米花据此判断服务有效
			s.writeJSON(w, http.StatusOK, s.user())
		default:
			s.writeJSON(w, http.StatusOK, map[string]any{"Items": []any{}, "TotalRecordCount": 0})
		}
	case strings.HasPrefix(path, "Items/") && strings.Contains(path, "/Images/"):
		s.handleImage(w, r, path)
	case strings.HasPrefix(path, "Items/") && strings.HasSuffix(path, "/PlaybackInfo"):
		s.handlePlaybackInfo(w, r, path)
	case strings.HasPrefix(path, "Items/") && !strings.Contains(strings.TrimPrefix(path, "Items/"), "/"):
		s.handleItem(w, path)
	case strings.HasPrefix(path, "Videos/") && (strings.Contains(path, "/stream") || strings.Contains(path, "/original")):
		s.handleStream(w, r, path)
	case strings.EqualFold(path, "Sessions/Playing/Progress"), strings.EqualFold(path, "Sessions/Playing/Stopped"):
		w.WriteHeader(http.StatusNoContent)
	case strings.EqualFold(path, "System/Info"):
		s.writeJSON(w, http.StatusOK, s.publicInfo())
	case strings.EqualFold(path, "Users/Query"), strings.EqualFold(path, "Users"):
		// 客户端列举用户
		s.writeJSON(w, http.StatusOK, map[string]any{
			"Items":            []any{s.user()},
			"TotalRecordCount": 1,
		})
	case strings.HasPrefix(path, "Users/") && strings.Contains(path, "/Items/"):
		// /Users/{id}/Items/{itemid} 形式，回退到 item 详情
		s.handleItem(w, "Items/"+path[strings.LastIndex(path, "/")+1:])
	case strings.EqualFold(path, "Items"), strings.EqualFold(path, "Items/Query"),
		strings.EqualFold(path, "Users/Query/Items"):
		s.handleItems(w, r)
	case strings.HasSuffix(path, "/Items/Query"):
		// POST /Users/{id}/Items/Query —— 部分客户端用它拉取影片列表
		s.handleItems(w, r)
	case strings.EqualFold(path, "Library/MediaFolders"), strings.EqualFold(path, "Library/SelectableMediaFolders"):
		s.writeJSON(w, http.StatusOK, map[string]any{
			"Items":            []any{map[string]any{"Id": moviesID, "Name": "电影", "CollectionType": "movies"}},
			"TotalRecordCount": 1,
		})
	case strings.HasPrefix(path, "Artists"), strings.HasPrefix(path, "Genres"),
		strings.HasPrefix(path, "Studios"), strings.HasPrefix(path, "Movies"),
		strings.HasPrefix(path, "Shows"), strings.HasPrefix(path, "Search"),
		strings.HasPrefix(path, "LiveTv"), strings.HasPrefix(path, "Playlists"):
		// 未实现的媒体分类统一返回空列表，避免客户端判定服务异常
		s.writeJSON(w, http.StatusOK, map[string]any{"Items": []any{}, "TotalRecordCount": 0})
	case strings.EqualFold(path, "Sessions"), strings.HasPrefix(path, "Sessions/"):
		s.writeJSON(w, http.StatusOK, []any{})
	case strings.HasPrefix(path, "System/"), strings.HasPrefix(path, "Branding"),
		strings.HasPrefix(path, "Localization"), strings.HasPrefix(path, "DisplayPreferences"):
		s.writeJSON(w, http.StatusOK, map[string]any{})
	default:
		// 未知 GET 接口返回空结果而非 404，部分客户端会把 404 当作服务断开
		if r.Method == http.MethodGet && s.authorized(r) {
			s.writeJSON(w, http.StatusOK, map[string]any{"Items": []any{}, "TotalRecordCount": 0})
			return
		}
		s.log.Warn("emby unhandled", "path", path, "method", r.Method)
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Not Found"})
	}
}

func (s *Server) publicInfo() map[string]any {
	return map[string]any{
		"ServerName":              serverName,
		"Version":                 "4.8.0.80",
		"ProductName":             "Emby Server",
		"Id":                      serverID,
		"ServerId":                serverID,
		"OperatingSystem":         "Linux",
		"StartupWizardCompleted":  true,
		"HasUpdateAvailable":      false,
		"LocalAddress":            "",
		"RemoteAddress":           "",
		"ApiExtensions":           []string{},
		"MacAddress":              "",
		"ProgramDataPath":         "/data",
		"ItemsByNamePath":         "/data",
		"TranscodeTempPath":       "/tmp",
		"CachePath":               "/tmp",
		"LogPath":                 "/tmp",
		"HttpServerPort":          443,
		"HttpsServerPort":         443,
		"SupportsHttps":           true,
		"IsStartupWizardComplete": true,
	}
}

func (s *Server) user() map[string]any {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	return map[string]any{
		"Id":                    userID,
		"Name":                  s.username(context.Background()),
		"ServerId":              serverID,
		"HasPassword":           true,
		"HasConfiguredPassword": true,
		"EnableAutoLogin":       false,
		"LastLoginDate":         now,
		"LastActivityDate":      now,
		"ConnectLinkResult":     nil,
		"Policy": map[string]any{
			"IsAdministrator":         true,
			"EnableMediaPlayback":     true,
			"EnableAllFolders":        true,
			"EnableAllChannels":       true,
			"EnableAllDevices":        true,
			"IsHidden":                false,
			"IsDisabled":              false,
			"EnableRemoteAccess":      true,
			"MaxSimultaneousSessions": 0,
		},
		// 客户端（如爆米花）会读 User.Configuration 里的端口重建连接。
		// 必须与公网实际入口一致（443），否则它会去连 8096/8920 不通的端口，
		// 表现为服务端全 200、客户端却报"尝试连接时发生错误"。
		"Configuration": map[string]any{
			"HttpServerPort":  443,
			"HttpsServerPort": 443,
		},
	}
}

func (s *Server) username(ctx context.Context) string {
	if s.configs != nil {
		if v, ok, err := s.configs.Get(ctx, configAdminUsername); err == nil && ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return defaultAdminUser
}

func (s *Server) authorized(r *http.Request) bool {
	tok := r.Header.Get("X-Emby-Token")
	if tok == "" {
		tok = r.URL.Query().Get("api_key")
	}
	if tok == "" {
		tok = r.URL.Query().Get("ApiKey")
	}
	if tok == "" {
		auth := r.Header.Get("X-Emby-Authorization")
		if auth == "" {
			auth = r.Header.Get("Authorization")
		}
		// 兼容 MediaBrowser Token="xxx" / Emby Token="xxx" / Token=xxx 等格式
		for _, key := range []string{"Token=\"", "Token=", "token="} {
			if i := strings.Index(auth, key); i >= 0 {
				rest := strings.TrimSpace(auth[i+len(key):])
				if strings.HasPrefix(auth, key[:6]) && strings.HasSuffix(key, "\"") {
					if j := strings.Index(rest, "\""); j >= 0 {
						tok = rest[:j]
						break
					}
				} else if j := strings.IndexAny(rest, " ,\""); j >= 0 {
					tok = rest[:j]
					break
				}
			}
		}
	}
	return tok != "" && tok == s.token
}

// parseEmbyAuthHeader 解析客户端 X-Emby-Authorization 头里的 key="value" 字段。
// 形如：Emby UserId="...", Device="PJD110", DeviceId="14189f91f2fd9d39", Version="2.12.14"
// 或：MediaBrowser Client="Filmly", Device="x", DeviceId="x", Version="2.12.14"
func parseEmbyAuthHeader(h string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(h, ",") {
		part = strings.TrimSpace(part)
		i := strings.Index(part, `="`)
		if i <= 0 {
			continue
		}
		key := strings.TrimSpace(part[:i])
		rest := part[i+2:]
		if j := strings.Index(rest, `"`); j >= 0 {
			out[key] = rest[:j]
		}
	}
	return out
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var payload struct {
		Username string `json:"Username"`
		Pw       string `json:"Pw"`
		Password string `json:"Password"`
	}
	// 兼容 form 编码（部分客户端用 form 而非 JSON）
	if !strings.Contains(string(body), "{") {
		vals, _ := url.ParseQuery(string(body))
		payload.Username = vals.Get("Username")
		payload.Pw = vals.Get("Pw")
		payload.Password = vals.Get("Password")
	} else {
		_ = json.Unmarshal(body, &payload)
	}
	if payload.Pw == "" {
		payload.Pw = payload.Password
	}
	ctx := r.Context()
	expectedUser := s.username(ctx)
	// 记录认证请求细节，便于排查客户端拿到 200 仍判定连接失败的问题（密码脱敏）。
	s.log.Info("emby authenticate input",
		"username", payload.Username,
		"hasPw", payload.Pw != "",
		"body", string(body),
		"authHeader", r.Header.Get("X-Emby-Authorization"),
		"clientQuery", r.URL.Query().Get("X-Emby-Client"))
	if payload.Username != expectedUser || !s.checkPassword(ctx, payload.Pw) {
		s.writeJSON(w, http.StatusUnauthorized, map[string]any{"Message": "Invalid username or password"})
		return
	}
	// 关键：SessionInfo 的 Client/DeviceId/DeviceName/ApplicationVersion 必须原样回填
	// 客户端在 X-Emby-Authorization 头里上报的真实值。之前写死 "LitePan"/"litepan-device"，
	// 爆米花发现会话设备身份与自己不符（它后续请求带 DeviceId="14189f91f2fd9d39"），
	// 判定会话无效 → 反复拉 Users/Items 重建会话 → 全 200 仍报"尝试连接时发生错误"。
	authFields := parseEmbyAuthHeader(r.Header.Get("X-Emby-Authorization"))
	sessionClient := authFields["Client"]
	if sessionClient == "" {
		sessionClient = r.URL.Query().Get("X-Emby-Client")
	}
	if sessionClient == "" {
		sessionClient = "LitePan"
	}
	sessionDeviceID := authFields["DeviceId"]
	if sessionDeviceID == "" {
		sessionDeviceID = "litepan-device"
	}
	sessionDeviceName := authFields["Device"]
	if sessionDeviceName == "" {
		sessionDeviceName = "LitePan"
	}
	sessionVersion := authFields["Version"]
	if sessionVersion == "" {
		sessionVersion = "4.8.0.80"
	}
	s.log.Info("emby auth session device", "client", sessionClient,
		"deviceId", sessionDeviceID, "deviceName", sessionDeviceName, "version", sessionVersion)
	sessionInfo := map[string]any{
		"Id":                     s.token,
		"UserId":                 userID,
		"Client":                 sessionClient,
		"DeviceId":               sessionDeviceID,
		"DeviceName":             sessionDeviceName,
		"ClientType":             authFields["ClientType"],
		"ApplicationVersion":     sessionVersion,
		"RemoteEndPoint":         "",
		"PlayableMediaTypes":     "Video",
		"SupportedMediaTypes":    "Video",
		"SupportsRemoteControl":  true,
		"AdditionalUsers":        []any{},
		"NowViewingItem":         nil,
		"TranscodingProfileList": nil,
		"PlayState": map[string]any{
			"CanSeek":    false,
			"IsPaused":   false,
			"RepeatMode": "RepeatNone",
		},
		"Capabilities": map[string]any{
			"PlayableMediaTypes":   "Video",
			"SupportsMediaControl": true,
			"SupportedCommands":    []string{},
		},
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"User":        s.user(),
		"SessionInfo": sessionInfo,
		"AccessToken": s.token,
		"ServerId":    serverID,
	})
}

func (s *Server) checkPassword(ctx context.Context, password string) bool {
	if s.configs == nil {
		return false
	}
	v, ok, err := s.configs.Get(ctx, configAdminPassword)
	if err != nil || !ok {
		return false
	}
	stored := strings.TrimSpace(v)
	if strings.HasPrefix(stored, "pbkdf2:") || strings.HasPrefix(stored, "scrypt:") {
		return security.CheckPasswordHash(stored, password)
	}
	return false
}

func (s *Server) handleViews(w http.ResponseWriter, r *http.Request) {
	view := map[string]any{
		"Id":             moviesID,
		"Name":           "电影",
		"CollectionType": "movies",
		"ItemType":       "CollectionFolder",
		"IsFolder":       true,
		"ChildCount":     len(s.lib.movies),
		"ImageTags":      map[string]string{"Primary": stableID("movies-view")},
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"Items":            []any{view},
		"TotalRecordCount": 1,
	})
}

func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	s.lib.mu.RLock()
	defer s.lib.mu.RUnlock()
	items := make([]any, 0, len(s.lib.movies))
	for _, m := range s.lib.movies {
		items = append(items, s.itemDTO(m))
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"Items":            items,
		"TotalRecordCount": len(items),
		"StartIndex":       0,
	})
}

func (s *Server) itemDTO(m movie) map[string]any {
	year := 0
	if n, err := strconv.Atoi(m.Year); err == nil {
		year = n
	}
	people := make([]any, 0, len(m.Actors))
	for _, a := range m.Actors {
		// 爆米花用 Moshi 解析 People，Id/Name/Type 为必填非空字段，
		// 缺失会导致整条详情反序列化失败（表现为详情页/播放报连接错误）。
		// PrimaryImageTag 非空才会触发客户端请求 /Items/{personId}/Images/Primary
		// 拉取演员头像；tag 用 personID 保证稳定。
		pid := personID(a)
		people = append(people, map[string]any{
			"Id":                pid,
			"Name":              a,
			"Type":              "Actor",
			"Role":              "",
			"PrimaryImageTag":   pid,
			"ImageTags":         map[string]string{"Primary": pid},
			"BackdropImageTags": []string{},
		})
	}
	imageTags := map[string]string{}
	if m.PosterPath != "" {
		imageTags["Primary"] = stableID(m.ID + "primary")
	}
	if m.BackdropPath != "" {
		imageTags["Backdrop"] = stableID(m.ID + "backdrop")
	}
	genres := m.Genres
	if genres == nil {
		genres = []string{}
	}
	// Emby 客户端（含爆米花）依赖 MediaSources 判断影片是否可播放。
	// 必须有 video MediaStream 与非零 RunTimeTicks，否则客户端会把媒体项
	// 判定为无效（不加载海报、反复拉列表后报连接错误）。
	runTimeTicks := int64(90 * 60 * 10_000_000) // 默认 90 分钟，仅用于占位让客户端识别为有效视频
	mediaStreams := []any{
		map[string]any{
			"Codec": "h264", "Type": "Video", "IsInterlaced": false,
			"Width": 1920, "Height": 1080, "BitRate": 4_000_000,
			"IsDefault": true, "IsForced": false, "Index": 0,
			"DisplayOrder": 0, "SupportsExternalStream": false,
		},
	}
	mediaSource := map[string]any{
		"Id":                   m.ID + "src",
		"Name":                 "Default",
		"Path":                 m.PlayURL,
		"Protocol":             "Http",
		"Type":                 "Default",
		"Container":            "mp4",
		"IsRemote":             true,
		"SupportsDirectPlay":   true,
		"SupportsDirectStream": true,
		"SupportsTranscoding":  false,
		"Size":                 4_000_000_000, // 非零，客户端据此认为有实际媒体内容
		"RunTimeTicks":         runTimeTicks,
		"MediaStreams":         mediaStreams,
	}
	dateCreated := m.AddedAt.UTC().Format("2006-01-02T15:04:05.000Z")
	// 真实 Emby 的 BaseItemDto 顶层带 PrimaryImageTag（与 ImageTags.Primary 同源），
	// 爆米花等海报墙客户端直接读该顶层字段来拼 Images/Primary?tag= 请求；
	// 缺失会被判定为"无海报/无效媒体项"，表现为反复拉列表后报连接错误。
	primaryTag := imageTags["Primary"]
	backdropTags := []string{}
	if m.BackdropPath != "" {
		backdropTags = append(backdropTags, stableID(m.ID+"backdrop"))
	}
	return map[string]any{
		"Id":                       m.ID,
		"Name":                     m.Title,
		"ServerId":                 serverID,
		"UserId":                   userID,
		"Type":                     "Movie",
		"MediaType":                "Video",
		"ProductionYear":           year,
		"Overview":                 m.Plot,
		"CommunityRating":          m.Rating,
		"Path":                     m.PlayURL,
		"Container":                "mp4",
		"IsFolder":                 false,
		"ImageTags":                imageTags,
		"PrimaryImageTag":          primaryTag,
		"BackdropImageTags":        backdropTags,
		"People":                   people,
		"Genres":                   genres,
		"DateCreated":              dateCreated,
		"PremiereDate":             dateCreated,
		"SortName":                 m.Title,
		"ForcedSortName":           m.Title,
		"ParentId":                 moviesID,
		"PlayAccess":               "Full",
		"LocationType":             "FileSystem",
		"SourceType":               "Library",
		"Chapters":                 []any{},
		"ChildCount":               0,
		"CanDelete":                false,
		"CanDownload":              true,
		"PrimaryImageAspectRatio":  1.7777778,
		"MediaSources":             []any{mediaSource},
		"MediaSourceCount":         1,
		"EnableMediaSourceDisplay": true,
		"SupportsMediaSource":      true,
		"UserData": map[string]any{
			"Played":               false,
			"PlaybackTicks":        0,
			"PlaybackPositionTicks": 0,
			"PlayCount":            0,
			"IsFavorite":           false,
			"CanDelete":            false,
			"CanDownload":          true,
		},
	}
}

func (s *Server) handleItem(w http.ResponseWriter, path string) {
	id := strings.TrimPrefix(path, "Items/")
	if id == moviesID || id == rootViewID {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"Id":             id,
			"Name":           "电影",
			"CollectionType": "movies",
			"ItemType":       "CollectionFolder",
			"IsFolder":       true,
			"ChildCount":     len(s.lib.movies),
		})
		return
	}
	s.lib.mu.RLock()
	defer s.lib.mu.RUnlock()
	idx, ok := s.lib.byID[id]
	if !ok || idx >= len(s.lib.movies) {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Item not found"})
		return
	}
	s.writeJSON(w, http.StatusOK, s.itemDTO(s.lib.movies[idx]))
}

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request, path string) {
	parts := strings.Split(path, "/")
	if len(parts) < 4 {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Not Found"})
		return
	}
	id := parts[1]
	kind := strings.ToLower(parts[3]) // primary / backdrop

	// 演员头像：id 是 personID（stableID("person:"+name)），反查演员名后
	// 通过 MetaTube 在线搜索获取头像并代理返回。
	s.lib.mu.RLock()
	actorName, isActor := s.lib.actors[id]
	s.lib.mu.RUnlock()
	if isActor && (kind == "primary" || kind == "") {
		s.serveActorImage(w, actorName)
		return
	}

	s.lib.mu.RLock()
	idx, ok := s.lib.byID[id]
	var m movie
	if ok && idx < len(s.lib.movies) {
		m = s.lib.movies[idx]
	}
	s.lib.mu.RUnlock()
	if !ok {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Item not found"})
		return
	}
	p := m.PosterPath
	if kind == "backdrop" || kind == "fanart" {
		p = m.BackdropPath
	}
	if p == "" {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Image not found"})
		return
	}
	f, err := os.Open(p)
	if err != nil {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Image not found"})
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Image not found"})
		return
	}
	ext := strings.ToLower(filepath.Ext(p))
	ct := mime.TypeByExtension(ext)
	if ct == "" {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", st.Size()))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handlePlaybackInfo(w http.ResponseWriter, r *http.Request, path string) {
	id := strings.TrimSuffix(strings.TrimPrefix(path, "Items/"), "/PlaybackInfo")
	s.lib.mu.RLock()
	idx, ok := s.lib.byID[id]
	var m movie
	if ok && idx < len(s.lib.movies) {
		m = s.lib.movies[idx]
	}
	s.lib.mu.RUnlock()
	if !ok {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Item not found"})
		return
	}
	source := map[string]any{
		"Id":                   m.ID,
		"Name":                 "Default",
		"Path":                 m.PlayURL,
		"Protocol":             "Http",
		"Type":                 "Default",
		"Container":            "mp4",
		"IsRemote":             true,
		"SupportsDirectPlay":   true,
		"SupportsDirectStream": true,
		"SupportsTranscoding":  false,
		"Size":                 0,
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"MediaSources":  []any{source},
		"PlaySessionId": s.token,
	})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, path string) {
	seg := strings.Split(path, "/")
	if len(seg) < 2 {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Not Found"})
		return
	}
	id := seg[1]
	s.lib.mu.RLock()
	idx, ok := s.lib.byID[id]
	var m movie
	if ok && idx < len(s.lib.movies) {
		m = s.lib.movies[idx]
	}
	s.lib.mu.RUnlock()
	if !ok || m.PlayURL == "" {
		s.writeJSON(w, http.StatusNotFound, map[string]any{"Message": "Stream not found"})
		return
	}
	http.Redirect(w, r, m.PlayURL, http.StatusFound)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	// 关键：先序列化到内存再一次性写出，带 Content-Length。
	// 之前用 json.NewEncoder(w) 直写会产生 transfer-encoding: chunked，
	// 爆米花等基于 OkHttp 的客户端对 chunked 的 Emby JSON 解析异常，
	// 表现为拿到 200 却反复重试并最终报"尝试连接时发生错误"。
	body, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte(`{"Message":"marshal error"}`)
	}
	body = append(body, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	// 真实 Emby/Jellyfin 在响应里带这些头，部分客户端据此识别服务类型与版本。
	w.Header().Set("X-Emby-Server-Id", serverID)
	w.Header().Set("X-Emby-Version", "4.8.0.80")
	w.Header().Set("X-Emby-Device-Id", "litepan-emby")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
