//go:build windows

package win32

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"qinshu/internal/config"
	"qinshu/internal/dict"
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsChild            = 0x40000000
	wsBorder           = 0x00800000
	wsVScroll          = 0x00200000
	wsTabStop          = 0x00000100
	wsGroup            = 0x00020000
	esAutoHScroll      = 0x00000080
	bsDefPushButton    = 0x00000001
	bsAutoRadioButton  = 0x00000009
	lbsNotify          = 0x00000002

	wmCommand      = 0x0111
	bmSetCheck     = 0x00F1
	bstUnchecked   = 0
	bstChecked     = 1
	lbAddString    = 0x0180
	lbDeleteString = 0x0182
	lbResetContent = 0x0184
	lbGetCurSel    = 0x0188

	dictEditAdd      = 1001
	dictEditDelete   = 1002
	dictEditClose    = 1003
	dictEditModePiny = 1004
	dictEditModeWubi = 1005
)

var (
	procSendMessageW         = modUser32.NewProc("SendMessageW")
	procGetWindowTextW       = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = modUser32.NewProc("GetWindowTextLengthW")
	procSetWindowTextW       = modUser32.NewProc("SetWindowTextW")

	errDictNoSelection = errors.New("请先在列表中选择一条词条")

	dictEditorOnce       sync.Once
	dictEditorClass      *uint16
	activeDictEditor     *dictEditorState
	dictEditorWndProcPtr = syscall.NewCallback(dictEditorWndProc)
)

// dictEditorState 个人常用词库编辑窗口状态；wubi=false 编辑个人拼音词库，wubi=true 编辑个人五笔词库。
type dictEditorState struct {
	app  *App
	hwnd uintptr
	wubi bool

	hCodeLabel uintptr
	hWord      uintptr
	hCode      uintptr
	hWeight    uintptr
	hList      uintptr

	hRadioPinyin uintptr
	hRadioWubi   uintptr

	pinyinEntries []dict.UserPinyinEntry
	wubiEntries   []dict.UserWubiEntry
}

func dictWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, int(n)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func dictSetWindowText(hwnd uintptr, text string) {
	t, _ := syscall.UTF16PtrFromString(text)
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(t)))
}

func (s *dictEditorState) reloadList() {
	s.pinyinEntries, s.wubiEntries = nil, nil
	labels := make([]string, 0)
	if s.wubi {
		s.wubiEntries = s.app.eng.Dict.UserWubiEntries()
		for _, e := range s.wubiEntries {
			labels = append(labels, fmt.Sprintf("%s    %s    %d", e.Word, e.Code, e.Weight))
		}
	} else {
		s.pinyinEntries = s.app.eng.Dict.UserPinyinEntries()
		for _, e := range s.pinyinEntries {
			labels = append(labels, fmt.Sprintf("%s    %s    %d", e.Word, e.Pinyin, e.Weight))
		}
	}
	_, _, _ = procSendMessageW.Call(s.hList, lbResetContent, 0, 0)
	for _, label := range labels {
		u, _ := syscall.UTF16PtrFromString(label)
		_, _, _ = procSendMessageW.Call(s.hList, lbAddString, 0, uintptr(unsafe.Pointer(u)))
	}
}

// applyMode 按当前词库类型刷新界面文案、默认权重与词条列表。
func (s *dictEditorState) applyMode() {
	codeLabel, defaultWeight := "拼音（连续全拼）：", "3000"
	checkPinyin, checkWubi := bstChecked, bstUnchecked
	if s.wubi {
		codeLabel, defaultWeight = "五笔编码（86版 a~y）：", strconv.Itoa(dict.DefaultUserWubiWeight)
		checkPinyin, checkWubi = bstUnchecked, bstChecked
	}
	dictSetWindowText(s.hCodeLabel, codeLabel)
	_, _, _ = procSendMessageW.Call(s.hRadioPinyin, bmSetCheck, uintptr(checkPinyin), 0)
	_, _, _ = procSendMessageW.Call(s.hRadioWubi, bmSetCheck, uintptr(checkWubi), 0)
	dictSetWindowText(s.hWord, "")
	dictSetWindowText(s.hCode, "")
	dictSetWindowText(s.hWeight, defaultWeight)
	s.reloadList()
}

// setMode 切换编辑中的个人词库类型。
func (s *dictEditorState) setMode(wubi bool) {
	if s.wubi == wubi {
		return
	}
	s.wubi = wubi
	s.applyMode()
}

// addCurrent 读取输入框内容，添加或更新当前词库的一条词条。
func (s *dictEditorState) addCurrent() error {
	word := dictWindowText(s.hWord)
	code := dictWindowText(s.hCode)
	weight, _ := strconv.Atoi(strings.TrimSpace(dictWindowText(s.hWeight)))
	if s.wubi {
		return s.app.eng.Dict.AddWubiEntry(word, code, weight)
	}
	return s.app.eng.Dict.AddPinyinEntry(word, code, weight)
}

// deleteSelected 删除列表中当前选中的词条；未选中时返回 errDictNoSelection。
func (s *dictEditorState) deleteSelected() error {
	idx, _, _ := procSendMessageW.Call(s.hList, lbGetCurSel, 0, 0)
	if int(idx) < 0 {
		return errDictNoSelection
	}
	if s.wubi {
		if int(idx) >= len(s.wubiEntries) {
			return errDictNoSelection
		}
		e := s.wubiEntries[int(idx)]
		return s.app.eng.Dict.RemoveWubiEntry(e.Word, e.Code)
	}
	if int(idx) >= len(s.pinyinEntries) {
		return errDictNoSelection
	}
	e := s.pinyinEntries[int(idx)]
	return s.app.eng.Dict.RemovePinyinEntry(e.Word, e.Pinyin)
}

// dictModeMismatchHint 在当前输入模式用不上刚添加的词条类型时，返回切换输入模式的提示，否则返回空串。
func dictModeMismatchHint(wubi bool, inputMode string) string {
	if wubi && inputMode == config.ModePinyin {
		return "\n\n注意：当前为纯拼音模式，五笔词条需切换到「五拼混输」或「纯五笔86模式」后输入才会出现。"
	}
	if !wubi && inputMode == config.ModeWubi {
		return "\n\n注意：当前为纯五笔86模式，拼音词条需切换到「五拼混输」或「纯拼音模式」后输入才会出现。"
	}
	return ""
}

func dictEditorWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmCommand:
		s := activeDictEditor
		if s == nil || s.hwnd != hwnd {
			break
		}
		switch int(wParam & 0xffff) {
		case dictEditModePiny:
			s.setMode(false)
			return 0
		case dictEditModeWubi:
			s.setMode(true)
			return 0
		case dictEditAdd:
			if err := s.addCurrent(); err != nil {
				ShowMessageBox(hwnd, "Qin书", err.Error(), MB_OK|MB_ICONERROR|MB_TOPMOST)
			} else {
				_, _, _ = procSetWindowTextW.Call(s.hWord, uintptr(0))
				_, _, _ = procSetWindowTextW.Call(s.hCode, uintptr(0))
				_, _, _ = procSetWindowTextW.Call(s.hWeight, uintptr(0))
				s.reloadList()
				done := "已添加，输入拼音即可选用"
				if s.wubi {
					done = "已添加，输入该五笔编码即可选用"
				}
				done += dictModeMismatchHint(s.wubi, s.app.eng.Config.InputMode)
				ShowMessageBox(hwnd, "Qin书", done, MB_OK|MB_ICONINFORMATION|MB_TOPMOST)
			}
			return 0
		case dictEditDelete:
			err := s.deleteSelected()
			if err == errDictNoSelection {
				ShowMessageBox(hwnd, "Qin书", err.Error(), MB_OK|MB_ICONINFORMATION|MB_TOPMOST)
			} else if err != nil {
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
// wubi=false 打开个人拼音词库，wubi=true 打开个人五笔词库；窗口内可随时切换。
func (a *App) openDictEditor(wubi bool) {
	if activeDictEditor != nil {
		_, _, _ = procSetForegroundWindow.Call(activeDictEditor.hwnd)
		activeDictEditor.setMode(wubi)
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
	const winW, winH = 560, 440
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

	s := &dictEditorState{app: a, hwnd: hwnd, wubi: wubi}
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

	// 词库类型切换：个人拼音词库 / 个人五笔词库
	s.hRadioPinyin = create("Button", "个人拼音词库", bsAutoRadioButton|wsGroup|wsTabStop, 20, 14, 120, 24, dictEditModePiny)
	s.hRadioWubi = create("Button", "个人五笔词库", bsAutoRadioButton|wsTabStop, 150, 14, 120, 24, dictEditModeWubi)

	create("Static", "词语：", 0, 20, 48, 60, 20, 0)
	s.hCodeLabel = create("Static", "", 0, 210, 48, 180, 20, 0)
	create("Static", "权重", 0, 465, 48, 60, 20, 0)
	s.hWord = create("Edit", "", esAutoHScroll|wsTabStop|wsBorder, 20, 72, 180, 24, 0)
	s.hCode = create("Edit", "", esAutoHScroll|wsTabStop|wsBorder, 210, 72, 180, 24, 0)
	s.hWeight = create("Edit", "", esAutoHScroll|wsTabStop|wsBorder, 465, 72, 70, 24, 0)
	create("Button", "添加 / 更新", bsDefPushButton|wsTabStop, 20, 110, 120, 28, dictEditAdd)
	create("Button", "删除选中", wsTabStop, 155, 110, 100, 28, dictEditDelete)
	create("Button", "关闭", wsTabStop, 440, 110, 95, 28, dictEditClose)
	s.hList = create("ListBox", "", lbsNotify|wsVScroll|wsTabStop|wsBorder, 20, 152, 515, 240, 0)
	s.applyMode()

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
