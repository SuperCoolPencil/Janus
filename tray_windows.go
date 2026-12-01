package main

import (
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	trayMessage        = win.WM_APP + 2
	showDesktopMessage = win.WM_APP + 3
)

func (ui *mountWindow) initTray() {
	ui.tray = win.NOTIFYICONDATA{
		CbSize:           uint32(unsafe.Sizeof(win.NOTIFYICONDATA{})),
		HWnd:             ui.window,
		UID:              1,
		UFlags:           win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP,
		UCallbackMessage: trayMessage,
		HIcon:            win.LoadIcon(0, win.MAKEINTRESOURCE(win.IDI_APPLICATION)),
	}
	tip, _ := windows.UTF16FromString("Janus")
	copy(ui.tray.SzTip[:], tip)
	ui.taskbarCreated = win.RegisterWindowMessage(wide("TaskbarCreated"))
	win.ChangeWindowMessageFilterEx(ui.window, trayMessage, win.MSGFLT_ALLOW, nil)
	if ui.taskbarCreated != 0 {
		win.ChangeWindowMessageFilterEx(ui.window, ui.taskbarCreated, win.MSGFLT_ALLOW, nil)
	}
}

func (ui *mountWindow) hideInTray() bool {
	if !win.Shell_NotifyIcon(win.NIM_ADD, &ui.tray) {
		setText(ui.status, "The notification area is unavailable.")
		return false
	}
	ui.inTray = true
	win.ShowWindow(ui.window, win.SW_HIDE)
	return true
}

func (ui *mountWindow) showFromTray() {
	win.ShowWindow(ui.window, win.SW_RESTORE)
	win.ShowWindow(ui.window, win.SW_SHOW)
	win.SetForegroundWindow(ui.window)
	win.Shell_NotifyIcon(win.NIM_DELETE, &ui.tray)
	ui.inTray = false
}

func (ui *mountWindow) handleTray(event uint32) {
	if !ui.inTray {
		return
	}
	switch event {
	case win.WM_LBUTTONUP:
		ui.showFromTray()
	case win.WM_RBUTTONUP:
		menu := win.CreatePopupMenu()
		if menu == 0 {
			ui.showFromTray()
			return
		}
		defer win.DestroyMenu(menu)
		for index, label := range []string{"Open Janus", "Exit"} {
			item := win.MENUITEMINFO{
				CbSize:     uint32(unsafe.Sizeof(win.MENUITEMINFO{})),
				FMask:      win.MIIM_ID | win.MIIM_STRING,
				WID:        uint32(index + 1),
				DwTypeData: wide(label),
			}
			win.InsertMenuItem(menu, uint32(index), true, &item)
		}
		var position win.POINT
		win.GetCursorPos(&position)
		win.SetForegroundWindow(ui.window)
		switch win.TrackPopupMenu(menu, win.TPM_RETURNCMD|win.TPM_RIGHTBUTTON, position.X, position.Y, 0, ui.window, nil) {
		case 1:
			ui.showFromTray()
		case 2:
			ui.exit()
		}
		win.PostMessage(ui.window, win.WM_NULL, 0, 0)
	}
}

func (ui *mountWindow) exit() {
	if ui.installingUpdate || ui.startupPending {
		return
	}
	ui.closing = true
	if ui.host != nil {
		ui.unmount()
		if !ui.closing && ui.inTray {
			ui.showFromTray()
		}
	} else if !ui.busy {
		win.DestroyWindow(ui.window)
	}
}
