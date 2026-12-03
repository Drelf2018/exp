//go:build windows

package main

// 本程序读写的一切本地文件都从 appDataDir() 出发：配置、登录态、数据库、日志，
// 全部是数据目录下的绝对路径，不依赖进程的工作目录。
//
// 数据目录按候选顺序挑选（%LOCALAPPDATA%、%APPDATA%、%TEMP%，最后是程序目录旁的
// <appID>-data），第一个真的能建出目录、能写进文件的地方胜出——安全软件可能拒绝在用户
// 目录下建文件夹，而写不进去的地方就不能当数据目录。

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// appDataDir 是这个程序占有的目录：它写的一切都该在它下面。名字取自 appID 而不是 .exe，
// 所以改文件名不会挪动程序自己的文件。同一进程里只挑选一次，被拒绝过的候选都记在
// appDataTried 里，错误框可以说出试过哪里、为什么不行。
var (
	appDataOnce   sync.Once
	appDataChosen string
	appDataTried  []string
)

// appDataDir 是本程序唯一会写东西的目录；一个候选都不可写时返回空串。
func appDataDir() string {
	appDataOnce.Do(func() {
		for _, dir := range appDataCandidates() {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				appDataTried = append(appDataTried, dir+"："+err.Error())
				continue
			}
			// 目录建出来不代表写得进去：有的东西只拦文件不拦目录，所以真写一个再删掉。
			probe, err := os.CreateTemp(dir, ".probe-*")
			if err != nil {
				appDataTried = append(appDataTried, dir+"："+err.Error())
				continue
			}
			name := probe.Name()
			probe.Close()
			_ = os.Remove(name)
			appDataChosen = dir
			return
		}
	})
	return appDataChosen
}

// appDataCandidates 是这个程序愿意接受的位置，按偏好排列。
func appDataCandidates() []string {
	var dirs []string
	for _, base := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA"), os.Getenv("TEMP")} {
		if base == "" {
			continue
		}
		dirs = append(dirs, filepath.Join(base, appID))
	}
	if dir, err := programDir(); err == nil {
		dirs = append(dirs, filepath.Join(dir, appID+"-data"))
	}
	return dirs
}

// appDataPath 是数据目录下的一个绝对路径；数据目录不可用时返回空串。
func appDataPath(name string) string {
	dir := appDataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// resolvePath 把一个本地路径变成绝对路径：相对路径一律落在数据目录下，绝对路径原样返回。
//
// 配置里的 State、Database、Logger.Filename 都是相对路径写法，运行时全部经过这里，
// 再交给 run 包——这样它们落在哪里由数据目录唯一决定，与进程工作目录无关。
func resolvePath(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	if abs := appDataPath(path); abs != "" {
		return abs
	}
	return path
}

// logPath 是这个程序写自己诊断信息的地方。注意它是托盘的诊断日志，与 run 包里按天轮转的
// 业务日志（config 里的 Logger.Filename）不是一回事。
func logPath() string {
	return appDataPath("app.log")
}

// programDir 是正在运行的 .exe 所在的目录，菜单把它当“程序目录”打开。它属于把目录放在
// 那里的人，不像 appDataDir 是本程序唯一会写的地方。
func programDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(exe), nil
}

// openLog 打开日志文件，上一份太大就另起一份。
func openLog() (*os.File, error) {
	path := logPath()
	if path == "" {
		return nil, fmt.Errorf("没有可写的数据目录: %s", strings.Join(appDataTried, "; "))
	}
	// 程序运行期间没有别的东西轮转这个文件，而一份要装几个月的程序会让它无限长大：
	// 留下上一份，另起一个新的。
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		old := path + ".old"
		// Windows 不会重命名覆盖一个还在那里的文件。
		_ = os.Remove(old)
		if err := os.Rename(path, old); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

// setupLogging 把本程序的日志记录送到 appDataDir 下的文件。
//
// 没有控制台（-H=windowsgui），不开这个文件的话每一行都进了一个没人看得见的 stderr。
// 一次 slog.SetDefault 就盖住标准库 log 与消息里的库（它们都写 slog.Default）；打不开文件
// 不是致命错误。
func setupLogging() {
	w, err := openLog()
	if err != nil {
		slog.Warn("logging to a file", "error", err)
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, nil)))
}
