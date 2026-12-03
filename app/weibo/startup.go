//go:build windows

package main

// 开机自启动：一条指向本程序的命令，写进当前用户的启动项。
//
// 用注册表而不是往“启动”文件夹里丢快捷方式——效果一样，但勾选状态能从同一个地方直接读
// 回来，谁也不必去某个文件夹里翻它到底生效了没有。
//
// 它用 golang.org/x/sys/windows/registry，不起子进程：本程序是 windowsgui，一个控制台
// 子进程要额外费功夫才能不让它的窗口闪出来（CREATE_NO_WINDOW，restart.go 里写明了）。

import (
	"log/slog"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// runKey 是当前用户的启动项。用 HKCU 而不是 HKLM：不需要管理员权限，而且“这个用户登录时
// 启动”本来就是用户自己的选择。
const runKey = `SoftwareMicrosoftWindowsCurrentVersionRun`

// autostartCommand 是写进注册表的那条命令：整个路径带引号，因为可执行文件的名字里有空格。
func autostartCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return `"` + exe + `"`, nil
}

// autostartEnabled 读取自启动现在是否开着，以及它是否真的会启动本程序。
//
// 一条有值但指向别处的项——程序在写入之后被挪动或改名了，一个可以解到任何地方的目录很容易
// 发生这种事——按未设置上报。勾选是关于下次登录的承诺，而 Windows 不会兑现这一条。把它读成
// 已设置还会让下一次点击关掉自启动而不是修好它，因为菜单是先问状态再写它的反面。
//
// 值的名字是 appID，不能改：改名会在启动项里留下第二条陈旧的命令。
func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	command, _, err := k.GetStringValue(appID)
	if err != nil || command == "" {
		return false
	}
	// 当本程序说不出自己的路径时——几乎不可能发生——就按注册表说的来：一次查询失败不是
	// 自启动关着的证据。
	want, err := autostartCommand()
	if err != nil {
		slog.Warn("autostart: cannot find this program's path", "error", err)
		return true
	}
	// 路径按 Windows 的规则不区分大小写地比较。
	return strings.EqualFold(command, want)
}

// setAutostart 设置或清除自启动，并报告**实际结果**：一次注册表写入可能被拒绝，而菜单的
// 勾必须与真实状态一致，不是与意图一致。
func setAutostart(on bool) bool {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		slog.Error("autostart: cannot open the startup key", "error", err)
		return autostartEnabled()
	}
	defer k.Close()

	if !on {
		if err := k.DeleteValue(appID); err != nil && err != registry.ErrNotExist {
			slog.Error("autostart: cannot remove the entry", "error", err)
		}
		return autostartEnabled()
	}
	command, err := autostartCommand()
	if err != nil {
		slog.Error("autostart: cannot find this program's path", "error", err)
		return autostartEnabled()
	}
	if err := k.SetStringValue(appID, command); err != nil {
		slog.Error("autostart: cannot write the entry", "error", err)
		return autostartEnabled()
	}
	slog.Info("autostart: entry written", "command", command)
	return autostartEnabled()
}
