//go:build windows

package main

// 命令行：在这里读一次，重启时整条原样交给接替的那一份。
//
// 托盘程序不会读完参数就忘掉。它会重启自己，而接替的那一份必须是同一个程序、被交代了
// 同样的事，所以 restart.go 转发的是到达时的整条命令行（options.args），不是有人记得在
// 调用点重新列出来的几个开关。这正是这个入口先于参数存在的原因：加一个选项，只需要一个
// 字段和一次注册就能被“读”，而“转发”不需要任何改动。
//
// --config 就是这个入口存在的意义。有窗口的程序可以把设置放进对话框，有控制台的程序可以
// 打印去哪里找；托盘两样都没有，所以只能从命令行知道。

import (
	"flag"
	"io"
)

// options 是命令行说的全部。
//
// args 是到达时的整条命令行，留给下一份接收。这个程序自己的开关——比如 --config——会是它
// 旁边的一个字段，外加 parseOptions 里的一次注册。
type options struct {
	// args 原样保留，重启时转交
	args []string
	// config 配置文件路径，与原来 cobra 的 --config/-c 一致
	config string
}

// parseOptions 读取 args。
//
// 用 flag 包来读，是因为 "-config value"、"--config=value" 这一小套语法是已经解决的问题，
// 不值得再解一遍。它自己的输出关掉：-H=windowsgui 下没有控制台接得住用法行，能把话放到
// 人面前的是调用者（main.go）。
func parseOptions(args []string) (*options, error) {
	opts := &options{args: args}

	fs := flag.NewFlagSet(appID, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.config, "config", "config.toml", "配置文件路径")
	fs.StringVar(&opts.config, "c", "config.toml", "配置文件路径（简写）")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return opts, nil
}
