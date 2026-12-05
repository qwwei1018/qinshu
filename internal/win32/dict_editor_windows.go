//go:build windows

package win32

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"qinshu/internal/dict"
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsChild            = 0x40000000
	wsBorder           = 0x00800000
	wsVScroll          = 0x00200000
	wsTabStop          = 0x00000100
	esAutoHScroll      = 0x00000080
	bsDefPushButton    = 0x00000001
	lbsNotify          = 0x00000002

	wmCommand      = 0x0111
	lbAddString    = 0x0180
	lbDeleteString = 0x0182
	lbResetContent = 0x0185
	lbGetCurSel    = 0x0188

	dictEditAdd    = 1001
	dictEditDelete = 1002
	dictEditClose  = 1003
)

var (
	procSendMessageW         = modUser32.NewProc("SendMessageW")
	procGetWindowTextW       = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = modUser32.NewProc("GetWindowTextLengthW")
	procSetWindowTextW       = modUser32.NewProc("SetWindowTextW")

	dictEditorOnce       sync.Once
	dictEditorClass      *uint16
	activeDictEditor     *dictEditorState
	dictEditorWndProcPtr = syscall.NewCallback(dictEditorWndProc)
)

type dictEditorState struct {
	app            *App
	hwnd           uintptr
	hWord, hPinyin uintptr
	hWeight, hList uintptr
	entries        []dict.UserPinyinEntry
}

func dictWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, int(n)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func (s *dictEditorState) reloadList() {
	s.entries = s.app.eng.Dict.UserPinyinEntries()
	_, _, _ = procSendMessageW.Call(s.hList, lbResetContent, 0, 0)
	for _, e := range s.entries {
		label := fmt.Sprintf("%s    %s    %d", e.Word, e.Pinyin, e.Weight)
		u, _ := syscall.UTF16PtrFromString(label)
		_, _, _ = procSendMessageW.Call(s.hList, lbAddString, 0, uintptr(unsafe.Pointer(u)))
	}
}

func dictEditorWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmCommand:
		s := activeDictEditor
		if s == nil || s.hwnd != hwnd {
			break
		}
		switch int(wParam & 0xffff) {
		case dictEditAdd:
			word := dictWindowText(s.hWord)
			pinyin := dictWindowText(s.hPinyin)
			weight, _ := strconv.Atoi(strings.TrimSpace(dictWindowText(s.hWeight)))
			if err := s.app.eng.Dict.AddPinyinEntry(word, pinyin, weight); err != nil {
				ShowMessageBox(hwnd, "Qin书", err.Error(), MB_OK|MB_ICONERROR|MB_TOPMOST)
			} else {
				_, _, _ = procSetWindowTextW.Call(s.hWord, uintptr(0))
				_, _, _ = procSetWindowTextW.Call(s.hPinyin, uintptr(0))
				_, _, _ = procSetWindowTextW.Call(s.hWeight, uintptr(0))
				s.reloadList()
				ShowMessageBox(hwnd, "Qin书", "已添加，输入拼音即可选用", MB_OK|MB_ICONINFORMATION|MB_TOPMOST)
			}
			return 0
		case dictEditDelete:
			idx, _, _ := procSendMessageW.Call(s.hList, lbGetCurSel, 0, 0)
			if int(idx) < 0 || int(idx) >= len(s.entries) {
				ShowMessageBox(hwnd, "Qin书", "请先在列表中选择一条词条", MB_OK|MB_ICONINFORMATION|MB_TOPMOST)
				return 0
			}
			e := s.entries[int(idx)]
			if err := s.app.eng.Dict.RemovePinyinEntry(e.Word, e.Pinyin); err != nil {
				ShowMessageBox(hwnd, "Qin书", err.Error(), MB_OK|MB_ICONERROR|MB_TOPMOST)
			} else {
				s.reloadList()
			}
			return 0
		case dictEditClose:
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		activeDictEditor = nil
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// openDictEditor 在 UI 线程上打开个人常用词库编辑窗口，并运行模态消息循环。
func (a *App) openDictEditor() {
	if activeDictEditor != nil {
		_, _, _ = procSetForegroundWindow.Call(activeDictEditor.hwnd)
		return
	}

	dictEditorOnce.Do(func() {
		cls, _ := syscall.UTF16PtrFromString("QinShuUserDictEditor")
		dictEditorClass = cls
		cursor, _, _ := procLoadCursorW.Call(0, uintptr(IDC_ARROW))
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   dictEditorWndProcPtr,
			HInstance:     a.hInst,
			HCursor:       cursor,
			LpszClassName: dictEditorClass,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	title, _ := syscall.UTF16PtrFromString("Qin书 — 个人常用词库（升级不丢）")
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
	const winW, winH = 560, 400
	x, y := (int(screenW)-winW)/2, (int(screenH)-winH)/2
	hwnd, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST,
		uintptr(unsafe.Pointer(dictEditorClass)),
		uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow|WS_VISIBLE,
		uintptr(x), uintptr(y), winW, winH,
		0, 0, a.hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	s := &dictEditorState{app: a, hwnd: hwnd}
	activeDictEditor = s

	create := func(class, text string, style uint32, x, y, w, h int, id uintptr) uintptr {
		cn, _ := syscall.UTF16PtrFromString(class)
		tn, _ := syscall.UTF16PtrFromString(text)
		hw, _, _ := procCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(tn)),
			uintptr(style|wsChild|WS_VISIBLE),
			uintptr(x), uintptr(y), uintptr(w), uintptr(h),
			hwnd, id, a.hInst, 0,
		)
		return hw
	}

	create("Static", "词语：", 0, 20, 20, 60, 20, 0)
	create("Static", "拼音（连续全拼）：", 0, 210, 20, 150, 20, 0)
	create("Static", "权重", 0, 465, 20, 60, 20, 0)
	s.hWord = create("Edit", "", esAutoHScroll|wsTabStop|wsBorder, 20, 44, 180, 24, 0)
	s.hPinyin = create("Edit", "", esAutoHScroll|wsTabStop|wsBorder, 210, 44, 180, 24, 0)
	s.hWeight = create("Edit", "3000", esAutoHScroll|wsTabStop|wsBorder, 465, 44, 70, 24, 0)
	create("Button", "添加 / 更新", bsDefPushButton|wsTabStop, 20, 82, 120, 28, dictEditAdd)
	create("Button", "删除选中", wsTabStop, 155, 82, 100, 28, dictEditDelete)
	create("Button", "关闭", wsTabStop, 440, 82, 95, 28, dictEditClose)
	s.hList = create("ListBox", "", lbsNotify|wsVScroll|wsTabStop|wsBorder, 20, 124, 515, 220, 0)
	s.reloadList()

	var msg msgStruct
	for activeDictEditor != nil {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			activeDictEditor = nil
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
