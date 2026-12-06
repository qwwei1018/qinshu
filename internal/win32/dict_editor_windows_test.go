//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"qinshu/internal/config"
)

const lbGetCount = 0x018B

// 个人词库编辑窗口每次刷新都先清空再重建词条列表；
// 清空依赖 LB_RESETCONTENT，该消息值一旦写错，旧条目会一直残留在列表里。
func TestListBoxResetContentClearsItems(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("ListBox")
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), 0, 0, 0, 0, 0, 0, 0, 0, hInst, 0)
	if hwnd == 0 {
		t.Fatalf("ListBox control not created")
	}
	defer procDestroyWindow.Call(hwnd)

	for _, text := range []string{"第一条", "第二条", "第三条"} {
		u, _ := syscall.UTF16PtrFromString(text)
		_, _, _ = procSendMessageW.Call(hwnd, lbAddString, 0, uintptr(unsafe.Pointer(u)))
	}
	if cnt, _, _ := procSendMessageW.Call(hwnd, lbGetCount, 0, 0); int(cnt) != 3 {
		t.Fatalf("expected 3 items before reset, got %d", cnt)
	}
	_, _, _ = procSendMessageW.Call(hwnd, lbResetContent, 0, 0)
	if cnt, _, _ := procSendMessageW.Call(hwnd, lbGetCount, 0, 0); int(cnt) != 0 {
		t.Fatalf("expected list to be empty after LB_RESETCONTENT, got %d items", cnt)
	}
}

// 纯五笔模式下拼音词条不会出现，纯拼音模式下五笔词条不会出现，此时添加词条应提示切换输入模式。
func TestDictModeMismatchHint(t *testing.T) {
	cases := []struct {
		wubi    bool
		mode    string
		wantMsg bool
	}{
		{wubi: false, mode: config.ModeWubi, wantMsg: true},
		{wubi: true, mode: config.ModePinyin, wantMsg: true},
		{wubi: false, mode: config.ModeMixed, wantMsg: false},
		{wubi: true, mode: config.ModeMixed, wantMsg: false},
		{wubi: false, mode: config.ModePinyin, wantMsg: false},
		{wubi: true, mode: config.ModeWubi, wantMsg: false},
	}
	for _, c := range cases {
		if got := dictModeMismatchHint(c.wubi, c.mode) != ""; got != c.wantMsg {
			t.Fatalf("hint(wubi=%v, mode=%s) present=%v, want %v", c.wubi, c.mode, got, c.wantMsg)
		}
	}
}
