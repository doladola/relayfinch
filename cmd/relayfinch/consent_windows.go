package main

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/sys/windows"
)

// Fail closed on a non-interactive window station. Only the native OK button
// can accept. Neither an environment variable nor an MCP argument can do so.
func desktopConfirm(title, body string) bool {
	user32 := windows.NewLazySystemDLL("user32.dll")
	const desktopReadObjects = 1
	desktop, _, _ := user32.NewProc("OpenInputDesktop").Call(0, 0, desktopReadObjects)
	require(desktop != 0, "interactive_desktop_required")
	defer user32.NewProc("CloseDesktop").Call(desktop)
	choice, err := windows.MessageBox(0, must(windows.UTF16PtrFromString(body)), must(windows.UTF16PtrFromString(title)),
		windows.MB_OKCANCEL|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING)
	check(err)
	const idOK = 1
	return choice == idOK
}

// Don't display ambiguous or truncated paths in consent dialogs.
func displayPath(path string) string {
	require(len([]rune(path)) <= 512 && strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}) < 0, "unsafe_display_path")
	return path
}

func confirmProject(id identity, permission string) bool {
	return desktopConfirm("RelayFinch · 确认外发项目内容", projectNotice(id, permission))
}

func projectNotice(id identity, permission string) string {
	access := "仅查看项目文件"
	if permission == "workspace-write" {
		access = "开发时可读写项目文件并运行测试"
	}
	return fmt.Sprintf("允许将这个项目的任务交给 OpenCode Go 吗？\n\n%s\n%s · %s\n\n%s。\n任务说明、读取的文件内容、命令输出和工具结果会发送给 OpenCode Go（%s），并消耗额度。\n\n此许可保存在本机，仅适用于以上目录，后续会话可复用，直到撤销或失效。取消将保留原有设置。",
		displayPath(id.dir), id.host, id.uid, access, model)
}
