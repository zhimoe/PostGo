package main

import (
	"bytes"
	"embed"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/websocket"

	"postgo/internal/engine"
	"postgo/internal/store"
)

const version = "0.1.0"

var appName = "PostGo"

//go:embed all:web
var assets embed.FS

func main() {
	mygo.App.SetName(appName)
	mygo.App.SetVersion(version)
	dataDir := os.Getenv("POSTGO_DATA_DIR")
	if dataDir == "" {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatal(err)
		}
		dataDir = dir
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		log.Fatal(err)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	if diagnostics, err := openAppLog(absDir); err == nil {
		defer diagnostics.Close()
	} else {
		log.Printf("无法打开诊断日志：%v", err)
	}
	st, err := openWorkspace(absDir)
	if err != nil {
		log.Printf("工作区打开失败：%v", err)
		mygo.App.WhenReady(func() {
			_, _ = mygo.Dialog.Message(mygo.MessageOptions{
				Type: mygo.MessageError, Message: "PostGo 无法打开工作区", Detail: err.Error(),
			})
			mygo.App.Quit()
		})
		_ = mygo.App.Run()
		return
	}
	defer st.Close()
	if err := st.WriteDemoHTTP(); err != nil {
		log.Printf("demo http: %v", err)
	}
	applyTheme(st.Settings().Theme)

	cookies, err := st.LoadCookies()
	if err != nil {
		log.Printf("读取工作区 Cookie: %v", err)
		return
	}
	api := newAPI(st, version, engine.NewPersistentJar(cookies, st.SaveCookies))
	mygo.Use(websocket.New(websocket.Options{
		Client: engine.WebSocketClient(st.Settings), MaxMessageSize: 1 << 20,
	}))
	mygo.BindAs("API", api)

	mygo.App.OnOpenFile(func(path string) {
		api.openPath(absFrom(path, ""))
	})
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		for _, arg := range args {
			if isHTTPPath(arg) {
				api.openPath(absFrom(arg, workingDir))
			}
		}
	})
	for _, arg := range os.Args[1:] {
		if isHTTPPath(arg) {
			api.openPath(absFrom(arg, ""))
		}
	}

	web, err := fs.Sub(assets, "web")
	if err != nil {
		log.Fatal(err)
	}
	mygo.SetFrontend(web)
	if runtime.GOOS == "darwin" {
		// The default File menu's Cmd+W closes the window; PostGo uses it to
		// close a tab, so the app menu has no File menu.
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Role: mygo.RoleEditMenu},
			{Role: mygo.RoleViewMenu},
			{Role: mygo.RoleWindowMenu},
		}))
	}

	mygo.App.WhenReady(func() {
		options := mygo.WindowOptions{
			Title:           "PostGo",
			URL:             "/",
			Width:           1360,
			Height:          880,
			MinWidth:        960,
			MinHeight:       620,
			StateKey:        "main",
			BackgroundColor: "light-dark(#f6f7f9, #15161a)",
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  44,
		}
		if runtime.GOOS == "darwin" {
			options.TrafficLightPosition = &mygo.Point{X: 16, Y: 14}
		}
		win := mygo.NewWindow(options)
		win.OnClose(api.onWindowClose)
		win.OnClosed(func() { mygo.App.Quit() })
		api.setWindow(win)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func openWorkspace(dir string) (*store.Store, error) {
	path := os.Getenv("POSTGO_WORKSPACE_PASSWORD_FILE")
	if path == "" {
		return store.OpenProtected(dir)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const maxPasswordFile = 4096
	raw, err := io.ReadAll(io.LimitReader(file, maxPasswordFile+1))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if len(raw) > maxPasswordFile {
		return nil, errors.New("工作区密码文件超过 4096 字节")
	}
	password := bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte("\n")), []byte("\r"))
	return store.OpenWithPassphrase(dir, password)
}

func isHTTPPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".http" || ext == ".rest"
}

func absFrom(path, workingDir string) string {
	if workingDir != "" && !filepath.IsAbs(path) {
		path = filepath.Join(workingDir, path)
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
