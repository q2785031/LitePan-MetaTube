package dav

import (
	"context"
	"net/http"
	"os"
	"strings"

	"golang.org/x/net/webdav"
)

// localMountPrefix 是本地 STRM 输出目录的只读 WebDAV 挂载点。
// 与 /dav（云盘账号）分开，避免把服务器本地文件混入网盘目录树。
const localMountPrefix = "/davstrm"

// readOnlyDir 只开放读取，拒绝 PUT / MKCOL / MOVE / DELETE。
type readOnlyDir struct {
	webdav.Dir
}

func (d readOnlyDir) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	if flag != os.O_RDONLY {
		return nil, os.ErrPermission
	}
	return d.Dir.OpenFile(ctx, name, flag, perm)
}

func (d readOnlyDir) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	return os.ErrPermission
}

func (d readOnlyDir) RemoveAll(ctx context.Context, name string) error {
	return os.ErrPermission
}

func (d readOnlyDir) Rename(ctx context.Context, oldName, newName string) error {
	return os.ErrPermission
}

func newLocalHandler(root string) http.Handler {
	return &webdav.Handler{
		Prefix:     localMountPrefix,
		FileSystem: readOnlyDir{webdav.Dir(root)},
		LockSystem: webdav.NewMemLS(),
	}
}

func isLocalMountPath(p string) bool {
	return p == localMountPrefix || strings.HasPrefix(p, localMountPrefix+"/")
}
