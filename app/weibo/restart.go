//go:build windows

package main

// “重启”项：把本程序的下一份起起来，然后让这一份走开。
//
// 下一份带着这一份收到的命令行（args.go），所以一个用 --config 配置起来的程序回来时还是
// 同样的配置。
//
// 这个程序里没有单实例锁，所以两份会重叠一下，没有什么需要协商。这个顺序换来的是：接替者
// 真的跑起来了，托盘才交出去；起不来的话，这一份还留在原地说明情况。

import (
	"log/slog"
	"os"
	"os/exec"
	"syscall"
)

// creationNoWindow 是 CreateProcess 的 CREATE_NO_WINDOW。本程序没有自己的控制台，一个
// 控制台程序不带这个标志启动，就会被分配一个全新的控制台窗口——那个一闪而过的黑框。
const creationNoWindow = 0x08000000

// successorCommand 是启动下一份的命令，交给“重启”项。它带着这一份的命令行，整条：
// args.go 说了为什么是转发而不是在这里重新列一遍。
//
// HideWindow 有意不设：Go 会把它变成 STARTF_USESHOWWINDOW 加 SW_HIDE，而一个 GUI 进程会
// 用 STARTUPINFO 里的值覆盖它*第一次* ShowWindow 的参数。CREATE_NO_WINDOW 对一个 GUI 程序
// 无害，而且万一这个程序将来不带 -H=windowsgui 构建，它也能挡住控制台出现。
func successorCommand(opts *options) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, opts.args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: creationNoWindow}
	return cmd, nil
}

// startSuccessor 启动那条命令，不等子进程：在 Windows 上它活得比这个进程久，而这个进程
// 还有托盘要收走。
func startSuccessor(opts *options) error {
	cmd, err := successorCommand(opts)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	slog.Info("restart: started the next copy", "path", cmd.Path, "args", cmd.Args[1:])
	return nil
}
