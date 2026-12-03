//go:build windows

package main

// 把一个地址或路径交给 shell：一次调用，用户拿什么关联了这种文件就用什么打开。

import (
	"log/slog"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

// swShownormal 是 SW_SHOWNORMAL，请 shell 打开某个东西时用的。
const swShownormal = 1

// shellOpen 把一个地址或任何别的文件交给 shell，让它像在资源管理器里双击一样打开——所以
// 是用户选定的浏览器、用户平时用的配置文件。ShellExecuteW 返回值大于 32 表示成功，小于
// 则是 shell 的错误码之一，失败按数字报告。
func shellOpen(target string) {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		slog.Error("shell open: cannot build the verb", "error", err)
		return
	}
	page, err := windows.UTF16PtrFromString(target)
	if err != nil {
		slog.Error("shell open: cannot build the target", "error", err)
		return
	}
	ret, _, _ := procShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(page)), 0, 0, swShownormal)
	if ret <= 32 {
		slog.Error("shell open failed", "target", target, "code", ret)
	}
}
