//go:build windows

package main

import (
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray icon and its menu are drawn with the Windows API itself: a hidden
// window receives the icon's clicks and the menu's commands, and the menu is
// built afresh each time it opens, from the entries' current state.

var (
	user32                     = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassEx        = user32.NewProc("RegisterClassExW")
	procCreateWindowEx         = user32.NewProc("CreateWindowExW")
	procDefWindowProc          = user32.NewProc("DefWindowProcW")
	procGetMessage             = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessage        = user32.NewProc("DispatchMessageW")
	procPostMessage            = user32.NewProc("PostMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procRegisterWindowMessage  = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenu             = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procCreateIconFromResource = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon            = user32.NewProc("DestroyIcon")
	procShellNotifyIcon        = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmEndSession  = 0x0016
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmApp         = 0x8000
	wmNull        = 0x0000
	wmIconClicked = wmApp + 1

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4
	nifInfo    = 0x10

	niifWarning          = 0x2
	niifError            = 0x3
	niifRespectQuietTime = 0x80

	// ninBalloonUserClick comes as the icon's message when its notification
	// is clicked.
	ninBalloonUserClick = 0x0405

	mfString    = 0x0
	mfGrayed    = 0x1
	mfChecked   = 0x8
	mfSeparator = 0x800

	tpmBottomAlign = 0x20
	smCxSmIcon     = 49
)

// trayWindowClass names the hidden window, so windows/check-installer.ps1
// can find it and send it menu commands.
const trayWindowClass = "DenWatcherTray"

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size            uint32
	window          windows.Handle
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            windows.Handle
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	version         uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guid            windows.GUID
	balloonIcon     windows.Handle
}

// windowClass is WNDCLASSEXW.
type windowClass struct {
	size       uint32
	style      uint32
	windowProc uintptr
	classExtra int32
	extra      int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	smallIcon  windows.Handle
}

// message is MSG.
type message struct {
	window  windows.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

// notifyIcon is the icon in the taskbar's notification area and its menu.
type notifyIcon struct {
	window windows.Handle
	// taskbarCreated is sent when Explorer restarts, which forgets the icon.
	taskbarCreated uintptr

	mu    sync.Mutex
	data  notifyIconData
	shown bool
	items []*menuItem
	// noticeClicked receives a value when a notification is clicked.
	noticeClicked chan struct{}
}

// menuItem is an entry of the menu. Its number, counted from 1 over the
// entries and separators in the order they were added, is its command.
type menuItem struct {
	owner     *notifyIcon
	id        uint16
	separator bool
	// clicked receives a value when the entry is picked.
	clicked chan struct{}

	// Guarded by owner.mu.
	title    string
	disabled bool
	checked  bool
	hidden   bool
}

// run creates the icon's window, calls ready and handles the window's
// messages until quit is called or the window is closed, as an update does.
//
//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) run(ready func()) error {
	// A window's messages arrive only on the thread that created it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return err
	}
	class := windows.StringToUTF16Ptr(trayWindowClass)
	wc := windowClass{
		windowProc: windows.NewCallback(n.windowProc),
		instance:   instance,
		className:  class,
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	// A hidden top-level window, not a message-only one: the installer
	// closes the tray icon by sending WM_CLOSE to the program's top-level
	// windows.
	window, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(""))), 0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
	if window == 0 {
		return err
	}
	n.window = windows.Handle(window)
	n.taskbarCreated, _, _ = procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))

	n.mu.Lock()
	n.data.size = uint32(unsafe.Sizeof(n.data))
	n.data.window = n.window
	n.data.id = 1
	n.data.flags = nifMessage
	n.data.callbackMessage = wmIconClicked
	n.mu.Unlock()

	ready()
	var msg message
	for {
		r, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(r) { //nolint:gosec // GetMessage returns a BOOL, -1 for an error
		case -1:
			return err
		case 0:
			return nil
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) windowProc(window, msg, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmIconClicked && (lParam == wmLButtonUp || lParam == wmRButtonUp):
		n.showMenu()
		return 0
	case msg == wmIconClicked && lParam == ninBalloonUserClick:
		select {
		case n.noticeClicked <- struct{}{}:
		default:
		}
		return 0
	case msg == wmCommand && wParam>>16 == 0:
		n.picked(uint16(wParam))
		return 0
	case msg == n.taskbarCreated && msg != 0:
		// Shell_NotifyIcon can make Windows hand this thread other messages
		// for the window while it waits, which may need mu, so it is called
		// from another goroutine, or here without holding mu.
		go func() {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.shown = false
			n.updateLocked()
		}()
		return 0
	case msg == wmEndSession && wParam != 0, msg == wmDestroy:
		n.mu.Lock()
		shown, data := n.shown, n.data
		n.shown = false
		n.mu.Unlock()
		if shown {
			_, _, _ = procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
		}
		if msg == wmDestroy {
			_, _, _ = procPostQuitMessage.Call(0)
		}
		return 0
	}
	// WM_CLOSE included, which destroys the window.
	r, _, _ := procDefWindowProc.Call(window, msg, wParam, lParam)
	return r
}

// quit removes the icon and ends run.
func (n *notifyIcon) quit() {
	_, _, _ = procPostMessage.Call(uintptr(n.window), wmClose, 0, 0)
}

// setIcon shows an icon file's image that suits the tray's size best.
//
//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) setIcon(file []byte) error {
	size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	image, err := iconImage(file, int(size))
	if err != nil {
		return err
	}
	const iconVersion = 0x00030000
	handle, _, err := procCreateIconFromResource.Call(uintptr(unsafe.Pointer(&image[0])), uintptr(len(image)), 1, iconVersion, size, size, 0)
	if handle == 0 {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	old := n.data.icon
	n.data.icon = windows.Handle(handle)
	n.data.flags |= nifIcon
	n.updateLocked()
	if old != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(old))
	}
	return nil
}

// setTooltip sets the text shown when the pointer rests on the icon.
func (n *notifyIcon) setTooltip(text string) {
	tip, _ := windows.UTF16FromString(text)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.data.tip = [128]uint16{}
	copy(n.data.tip[:len(n.data.tip)-1], tip)
	n.data.flags |= nifTip
	n.updateLocked()
}

// notify shows a notification from the icon, with a red sign when critical
// and a yellow one otherwise, and reports whether Windows took it. Windows
// holds it back itself while the user does not want to be disturbed.
//
//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) notify(title, text string, critical bool) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.shown {
		return false
	}
	// A copy, so the next change of the icon does not show it again.
	data := n.data
	data.flags |= nifInfo
	data.infoFlags = niifWarning | niifRespectQuietTime
	if critical {
		data.infoFlags = niifError | niifRespectQuietTime
	}
	heading, _ := windows.UTF16FromString(title)
	copy(data.infoTitle[:len(data.infoTitle)-1], heading)
	body, _ := windows.UTF16FromString(text)
	copy(data.info[:len(data.info)-1], body)
	r, _, _ := procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&data)))
	return r != 0
}

// updateLocked adds the icon, or shows its new image and tooltip. The icon
// is added once it has an image, so it never appears empty.
//
//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) updateLocked() {
	if n.data.icon == 0 {
		return
	}
	if !n.shown {
		r, _, _ := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&n.data)))
		n.shown = r != 0
		return
	}
	_, _, _ = procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&n.data)))
}

func (n *notifyIcon) addItem(title string) *menuItem {
	n.mu.Lock()
	defer n.mu.Unlock()
	item := &menuItem{owner: n, id: uint16(len(n.items) + 1), title: title, clicked: make(chan struct{}, 1)} //nolint:gosec // a few dozen entries
	n.items = append(n.items, item)
	return item
}

func (n *notifyIcon) addSeparator() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.items = append(n.items, &menuItem{owner: n, id: uint16(len(n.items) + 1), separator: true}) //nolint:gosec // a few dozen entries
}

// showMenu opens the menu where the pointer is.
//
//nolint:gosec // the Windows API takes pointers, which needs unsafe.
func (n *notifyIcon) showMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer func() { _, _, _ = procDestroyMenu.Call(menu) }()
	n.mu.Lock()
	for _, item := range n.items {
		switch {
		case item.separator:
			_, _, _ = procAppendMenu.Call(menu, mfSeparator, 0, 0)
		case !item.hidden:
			flags := uintptr(mfString)
			if item.disabled {
				flags |= mfGrayed
			}
			if item.checked {
				flags |= mfChecked
			}
			// A single & would underline the next letter.
			title := windows.StringToUTF16Ptr(strings.ReplaceAll(item.title, "&", "&&"))
			_, _, _ = procAppendMenu.Call(menu, flags, uintptr(item.id), uintptr(unsafe.Pointer(title)))
		}
	}
	n.mu.Unlock()
	var point struct{ x, y int32 }
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&point))); r == 0 {
		return
	}
	// Without this the menu stays open when clicking elsewhere.
	_, _, _ = procSetForegroundWindow.Call(uintptr(n.window))
	// Screens left of or above the main one have negative coordinates, which
	// the conversion keeps as Windows reads them.
	_, _, _ = procTrackPopupMenu.Call(menu, tpmBottomAlign, uintptr(point.x), uintptr(point.y), 0, uintptr(n.window), 0)
	_, _, _ = procPostMessage.Call(uintptr(n.window), wmNull, 0, 0)
}

// picked passes a menu command on to the entry's channel.
func (n *notifyIcon) picked(id uint16) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if id == 0 || int(id) > len(n.items) {
		return
	}
	item := n.items[id-1]
	if item.separator {
		return
	}
	select {
	case item.clicked <- struct{}{}:
	default:
	}
}

func (m *menuItem) set(change func()) {
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	change()
}

func (m *menuItem) setTitle(title string) { m.set(func() { m.title = title }) }
func (m *menuItem) enable()               { m.set(func() { m.disabled = false }) }
func (m *menuItem) disable()              { m.set(func() { m.disabled = true }) }
func (m *menuItem) check(on bool)         { m.set(func() { m.checked = on }) }
func (m *menuItem) show()                 { m.set(func() { m.hidden = false }) }
func (m *menuItem) hide()                 { m.set(func() { m.hidden = true }) }
