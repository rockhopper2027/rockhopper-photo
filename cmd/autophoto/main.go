package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/modelapi"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app"
	desktop "autophoto/internal/ui"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Auto Photo:", err)
		os.Exit(1)
	}
}
func run() error {
	syscall.Umask(0077)
	// The software renderer avoids a costly GL probe on Linux. Retain explicit
	// GPU preferences for users with a supported hardware driver.
	if _, ok := os.LookupEnv("MYGO_GPU"); !ok {
		_ = os.Setenv("MYGO_GPU", "0")
	}
	if os.Getenv("MYGO_GPU") == "0" && os.Getenv("GDK_GL") == "" {
		_ = os.Setenv("GDK_GL", "disable")
	}
	debug.SetMemoryLimit(256 << 20)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "share")
	}
	root := flag.String("data", filepath.Join(base, "auto-photo"), "私有工作区绝对路径")
	folder := flag.String("import", "", "启动后仅索引指定目录的第一层")
	flag.Parse()
	store, err := sqlite.Open(*root)
	if err != nil {
		return err
	}
	defer store.Close()
	lib, err := catalog.New(store.DB)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace := &app.Workspace{Root: *root, DB: store, Library: lib, Models: modelapi.Store{DB: store.DB}}
	if err = workspace.Init(ctx); err != nil {
		return err
	}
	a := desktop.New(ctx, workspace)
	mygo.App.WhenReady(func() {
		area := mygo.Screen.PrimaryDisplay().WorkArea
		width, height := initialSize(area.Width, area.Height)
		win := mygo.NewWindow(mygo.WindowOptions{Title: "Auto Photo", Width: width, Height: height, MinWidth: 1040, MinHeight: 680, Content: ui.View(a.View)})
		a.Start(win, *folder)
	})
	err = mygo.App.Run()
	cancel()
	a.Wait()
	return err
}

// Keep the title bar and desktop controls accessible on laptop displays.
// A compositor may not advertise a work area before the first window.
func initialSize(workWidth, workHeight int) (int, int) {
	width, height := 1320, 860
	if workWidth > 0 {
		width = max(1040, min(width, workWidth-36))
	}
	if workHeight > 0 {
		height = max(680, min(height, workHeight-60))
	}
	return width, height
}
