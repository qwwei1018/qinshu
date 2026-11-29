//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"qinshu/internal/config"
	"qinshu/internal/dict"
	"qinshu/internal/engine"
	"qinshu/internal/lansync"
	"qinshu/internal/win32"
)

func main() {
	tsfMode := flag.Bool("tsf", false, "以 Win11 原生 TSF COM 后端轻量服务模式运行（通过命名管道服务 QinShuTSF.dll）")
	flag.Parse()

	// 低资源占用优化：适配十万级内置五笔86与拼音大词库，避免在 64MB 边界频繁触发 GC
	debug.SetGCPercent(60)
	debug.SetMemoryLimit(160 << 20)

	baseDir := config.BaseDir()
	userDataDir := config.UserDataDir(baseDir)
	cfg := config.Load(baseDir)
	dictionary := dict.NewWithUserDir(filepath.Join(baseDir, "data"), userDataDir)
	defer dictionary.FlushUserDict()

	// 启动局域网被动增量同步服务（不轮询、不主动广播，空闲 0% CPU 休眠等待手机端每日一次请求）
	if lanSrv, err := lansync.Start(cfg, dictionary, userDataDir); err == nil && lanSrv != nil {
		defer lanSrv.Close()
	}

	eng := engine.New(cfg, dictionary, baseDir)

	if err := win32.RunApp(eng, baseDir, *tsfMode); err != nil {
		fmt.Fprintf(os.Stderr, "Qin书输入法启动失败: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}
