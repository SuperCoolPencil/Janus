package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"github.com/supercoolpencil/janus/disk"
	"github.com/supercoolpencil/janus/ext4"
	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/windows"
)

type partitionChoice struct {
	disk, partition int
	uuid            [16]byte
	label           string
}

func ext4Partitions() []partitionChoice {
	paths, _ := disk.EnumerateDisks()
	var choices []partitionChoice
	for _, path := range paths {
		number := physicalDiskNumber(path)
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		_, partitions, err := disk.ProbePartitions(file)
		if err == nil {
			for _, partition := range partitions {
				if partition.Type != disk.TypeLinuxData {
					continue
				}
				fs, err := ext4.NewFileSystem(disk.NewPartitionReader(file, &partition))
				if err != nil {
					continue
				}
				sb, err := fs.ReadSuperBlock()
				if err != nil {
					continue
				}
				name, _, _ := bytes.Cut(sb.S_volume_name[:], []byte{0})
				label := string(name)
				if label == "" {
					label = "ext4"
				}
				choices = append(choices, partitionChoice{number, partition.Number, sb.S_uuid,
					fmt.Sprintf("%s  |  Disk %d, partition %d  |  %.1f GiB",
						label, number, partition.Number, float64(partition.ByteSize())/(1<<30))})
			}
		}
		file.Close()
	}
	return choices
}

const (
	mountButtonID = 100
	refreshID     = 101
	startupID     = 102
	trayID        = 103
	mountEvent    = win.WM_APP + 1
	spinnerTimer  = 1
)

type mountUpdate struct {
	host          *fuse.FileSystemHost
	err           error
	unmountFailed *fuse.FileSystemHost
}

type mountWindow struct {
	window, partitions, drives, allUsers, button, refresh, status win.HWND
	choices                                                       []partitionChoice
	letters                                                       []string
	updates                                                       chan mountUpdate
	host                                                          *fuse.FileSystemHost
	busy, closing                                                 bool
	mountPending                                                  bool
	spinner                                                       win.HWND
	spinnerActive                                                 bool
	spinnerFrame                                                  int
	letter                                                        string
	startup, trayOption                                           win.HWND
	startupResults                                                chan startupSettingsResult
	startupPending                                                bool
	settings                                                      desktopSettings
	tray                                                          win.NOTIFYICONDATA
	taskbarCreated                                                uint32
	inTray                                                        bool
	updateStatus, updateButton, skipUpdate, laterUpdate           win.HWND
	update                                                        *availableUpdate
	updateResults                                                 chan updateResult
	installingUpdate                                              bool
}

func startDesktop() {
	// The executable also serves the CLI, so Windows starts it with a console.
	// Detach only for desktop mode, before requesting elevation or opening the window.
	freeConsole := windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole")
	freeConsole.Call()
	if err := runGUI(); err != nil {
		win.MessageBox(0, wide(err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
	}
}

func runGUI() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	autoStart := len(os.Args) == 3 && os.Args[2] == "--startup"
	if !windows.GetCurrentProcessToken().IsElevated() {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := "gui"
		if autoStart {
			args = "gui --startup"
		}
		if !win.ShellExecute(0, wide("runas"), wide(exe), wide(args), nil, win.SW_SHOWNORMAL) {
			return fmt.Errorf("Janus needs administrator access to read Linux partitions")
		}
		return nil
	}

	settings, err := readDesktopSettings()
	if err != nil {
		return err
	}
	if autoStart && settings.Startup == nil {
		return nil
	}
	class := wide("JanusDesktopWindow")
	if existing := win.FindWindow(class, nil); existing != 0 {
		if !autoStart {
			win.PostMessage(existing, showDesktopMessage, 0, 0)
		}
		return nil
	}
	ui := &mountWindow{
		updates:        make(chan mountUpdate, 2),
		updateResults:  make(chan updateResult, 1),
		startupResults: make(chan startupSettingsResult, 1),
		settings:       settings,
	}
	instance := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{
		CbSize:        uint32(unsafe.Sizeof(win.WNDCLASSEX{})),
		LpfnWndProc:   syscall.NewCallback(ui.windowProc),
		HInstance:     instance,
		HCursor:       win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)),
		HbrBackground: win.HBRUSH(win.COLOR_BTNFACE + 1),
		LpszClassName: class,
	}
	if win.RegisterClassEx(&wc) == 0 {
		return fmt.Errorf("could not register the Janus window")
	}
	ui.window = win.CreateWindowEx(0, class, wide("Janus"),
		win.WS_CAPTION|win.WS_SYSMENU|win.WS_MINIMIZEBOX, win.CW_USEDEFAULT, win.CW_USEDEFAULT,
		520, 348, 0, 0, instance, nil)
	if ui.window == 0 {
		return fmt.Errorf("could not open the Janus window")
	}
	ui.control("STATIC", "Linux partition", 0, 0, 20, 18, 460, 20)
	ui.partitions = ui.control("COMBOBOX", "", win.CBS_DROPDOWNLIST|win.WS_TABSTOP|win.WS_VSCROLL, 0, 20, 42, 460, 250)
	ui.control("STATIC", "Drive letter", 0, 0, 20, 80, 120, 20)
	ui.drives = ui.control("COMBOBOX", "", win.CBS_DROPDOWNLIST|win.WS_TABSTOP|win.WS_VSCROLL, 0, 20, 104, 85, 230)
	ui.allUsers = ui.control("BUTTON", "Show in File Explorer for all Windows users", win.BS_AUTOCHECKBOX|win.WS_TABSTOP, 0, 125, 104, 355, 25)
	win.SendMessage(ui.allUsers, win.BM_SETCHECK, win.BST_CHECKED, 0)
	ui.startup = ui.control("BUTTON", "Auto-mount this selection at Windows sign-in", win.BS_AUTOCHECKBOX|win.WS_TABSTOP, startupID, 20, 143, 460, 25)
	ui.trayOption = ui.control("BUTTON", "Close to notification area", win.BS_AUTOCHECKBOX|win.WS_TABSTOP, trayID, 20, 172, 460, 25)
	setChecked(ui.startup, settings.Startup != nil)
	setChecked(ui.trayOption, settings.CloseToTray)
	ui.status = ui.control("STATIC", "", 0, 0, 20, 211, 425, 35)
	ui.spinner = ui.control("STATIC", "", win.SS_CENTER, 0, 450, 211, 30, 20)
	ui.refresh = ui.control("BUTTON", "Refresh", win.WS_TABSTOP, refreshID, 20, 252, 100, 30)
	ui.button = ui.control("BUTTON", "Mount read-only", win.WS_TABSTOP, mountButtonID, 320, 252, 160, 30)
	ui.updateStatus = ui.control("STATIC", "", 0, 0, 20, 303, 460, 20)
	ui.updateButton = ui.control("BUTTON", "Yes", win.WS_TABSTOP, updateID, 20, 328, 80, 30)
	ui.skipUpdate = ui.control("BUTTON", "No", win.WS_TABSTOP, skipUpdateID, 110, 328, 80, 30)
	ui.laterUpdate = ui.control("BUTTON", "Remind me later (1 week)", win.WS_TABSTOP, laterUpdateID, 200, 328, 190, 30)
	ui.setUpdateVisible(false)
	ui.initTray()
	ui.reload("")
	ready := ui.restoreStartupSelection()
	win.ShowWindow(ui.window, win.SW_SHOW)
	win.SetFocus(ui.partitions)
	if autoStart && ready {
		ui.start()
	}
	go func() {
		if update := checkForUpdate(); update != nil {
			ui.publishUpdate(updateResult{release: update})
		}
	}()
	var message win.MSG
	for {
		switch int32(win.GetMessage(&message, 0, 0, 0)) {
		case -1:
			return fmt.Errorf("could not read Janus window messages")
		case 0:
			return nil
		}
		if !win.IsDialogMessage(ui.window, &message) {
			win.TranslateMessage(&message)
			win.DispatchMessage(&message)
		}
	}
}

func wide(text string) *uint16 {
	value, _ := windows.UTF16PtrFromString(text)
	return value
}

func setText(window win.HWND, text string) {
	win.SendMessage(window, win.WM_SETTEXT, 0, uintptr(unsafe.Pointer(wide(text))))
}

func (ui *mountWindow) updateSpinner() {
	active := ui.mountPending || ui.startupPending || ui.installingUpdate
	if active == ui.spinnerActive {
		return
	}
	ui.spinnerActive = active
	if active {
		ui.spinnerFrame = 0
		setText(ui.spinner, "◐")
		win.SetTimer(ui.window, spinnerTimer, 125, 0)
	} else {
		win.KillTimer(ui.window, spinnerTimer)
		setText(ui.spinner, "")
	}
}

func (ui *mountWindow) control(class, caption string, style uint32, id win.HMENU, x, y, width, height int32) win.HWND {
	control := win.CreateWindowEx(0, wide(class), wide(caption), win.WS_CHILD|win.WS_VISIBLE|style,
		x, y, width, height, ui.window, id, win.GetModuleHandle(nil), nil)
	win.SendMessage(control, win.WM_SETFONT, uintptr(win.GetStockObject(win.DEFAULT_GUI_FONT)), 1)
	return control
}

func addChoice(control win.HWND, label string) {
	win.SendMessage(control, win.CB_ADDSTRING, 0, uintptr(unsafe.Pointer(wide(label))))
}

func (ui *mountWindow) reload(status string) {
	ui.choices = ext4Partitions()
	win.SendMessage(ui.partitions, win.CB_RESETCONTENT, 0, 0)
	for _, choice := range ui.choices {
		addChoice(ui.partitions, choice.label)
	}
	win.SendMessage(ui.partitions, win.CB_SETCURSEL, 0, 0)
	ui.letters = nil
	win.SendMessage(ui.drives, win.CB_RESETCONTENT, 0, 0)
	mask, err := windows.GetLogicalDrives()
	if err == nil {
		for index := uint(3); index < 26; index++ {
			if mask&(1<<index) == 0 {
				letter := fmt.Sprintf("%c:", 'A'+index)
				ui.letters = append(ui.letters, letter)
				addChoice(ui.drives, letter)
			}
		}
	}
	win.SendMessage(ui.drives, win.CB_SETCURSEL, 0, 0)
	win.EnableWindow(ui.button, len(ui.choices) > 0 && len(ui.letters) > 0)
	switch {
	case len(ui.choices) == 0:
		status = "No ext4 partitions found."
	case len(ui.letters) == 0:
		status = "No available drive letters."
	case status == "":
		status = "Ready to mount read-only."
	}
	setText(ui.status, status)
}

func (ui *mountWindow) selection() (partitionChoice, string, bool) {
	partition := int(win.SendMessage(ui.partitions, win.CB_GETCURSEL, 0, 0))
	drive := int(win.SendMessage(ui.drives, win.CB_GETCURSEL, 0, 0))
	if partition < 0 || partition >= len(ui.choices) || drive < 0 || drive >= len(ui.letters) {
		return partitionChoice{}, "", false
	}
	return ui.choices[partition], ui.letters[drive], true
}

func (ui *mountWindow) start() {
	choice, letter, ok := ui.selection()
	if !ok {
		return
	}
	ui.letter = letter
	target := ui.letter
	if win.SendMessage(ui.allUsers, win.BM_GETCHECK, 0, 0) == win.BST_CHECKED {
		target = allUsersMountPoint(target)
	}
	ui.busy = true
	ui.mountPending = true
	ui.updateSpinner()
	for _, control := range []win.HWND{ui.partitions, ui.drives, ui.allUsers, ui.refresh, ui.button} {
		win.EnableWindow(control, false)
	}
	setText(ui.status, "Preparing the read-only mount…")
	post := func(update mountUpdate) {
		ui.updates <- update
		win.PostMessage(ui.window, mountEvent, 0, 0)
	}
	go func() {
		if err := runInstall(); err != nil {
			post(mountUpdate{err: err})
			return
		}
		err := mountPartition(target, choice.disk, choice.partition, &choice.uuid, func(host *fuse.FileSystemHost) {
			post(mountUpdate{host: host})
		})
		post(mountUpdate{err: err})
	}()
}

func (ui *mountWindow) unmount() {
	if ui.mountPending {
		return
	}
	ui.mountPending = true
	ui.updateSpinner()
	setText(ui.status, "Unmounting…")
	win.EnableWindow(ui.button, false)
	host := ui.host
	go func() {
		if !host.Unmount() {
			ui.updates <- mountUpdate{unmountFailed: host}
			win.PostMessage(ui.window, mountEvent, 0, 0)
		}
	}()
}

func (ui *mountWindow) windowProc(window win.HWND, message uint32, wParam, lParam uintptr) uintptr {
	if ui.taskbarCreated != 0 && message == ui.taskbarCreated && ui.inTray {
		if !win.Shell_NotifyIcon(win.NIM_ADD, &ui.tray) {
			ui.showFromTray()
		}
		return 0
	}
	switch message {
	case win.WM_TIMER:
		if wParam == spinnerTimer {
			if ui.spinnerActive {
				frames := [...]string{"◐", "◓", "◑", "◒"}
				ui.spinnerFrame = (ui.spinnerFrame + 1) % len(frames)
				setText(ui.spinner, frames[ui.spinnerFrame])
			}
			return 0
		}
	case startupSettingsEvent:
		ui.finishStartupChange()
		return 0
	case updateEvent:
		ui.handleUpdate()
		return 0
	case showDesktopMessage:
		ui.showFromTray()
		return 0
	case trayMessage:
		ui.handleTray(uint32(lParam))
		return 0
	case win.WM_COMMAND:
		switch uint16(wParam) {
		case updateID:
			ui.updateClicked()
		case skipUpdateID:
			ui.dismissUpdate(false)
		case laterUpdateID:
			ui.dismissUpdate(true)
		case startupID:
			ui.changeStartup()
		case trayID:
			ui.changeTraySetting()
		case refreshID:
			ui.reload("")
		case mountButtonID:
			if ui.host != nil {
				ui.unmount()
			} else if !ui.busy && !ui.installingUpdate {
				ui.start()
			}
		}
	case mountEvent:
		update := <-ui.updates
		if update.unmountFailed != nil && ui.host != update.unmountFailed {
			return 0
		}
		ui.mountPending = false
		ui.updateSpinner()
		if update.unmountFailed != nil {
			ui.closing = false
			setText(ui.status, "Could not unmount. Close files on the drive and try again.")
			win.EnableWindow(ui.button, true)
			if ui.inTray {
				ui.showFromTray()
			}
			return 0
		}
		ui.host = update.host
		if ui.host != nil {
			if ui.closing {
				ui.unmount()
				return 0
			}
			setText(ui.status, "Mounted read-only as "+ui.letter)
			setText(ui.button, "Unmount")
			win.EnableWindow(ui.button, true)
			return 0
		}
		ui.busy = false
		if ui.closing {
			win.DestroyWindow(window)
			return 0
		}
		for _, control := range []win.HWND{ui.partitions, ui.drives, ui.allUsers, ui.refresh} {
			win.EnableWindow(control, true)
		}
		setText(ui.button, "Mount read-only")
		ui.reload("Drive unmounted.")
		if update.err != nil {
			setText(ui.status, "Mount failed.")
			win.MessageBox(window, wide(update.err.Error()), wide("Janus"), win.MB_OK|win.MB_ICONERROR)
		}
	case win.WM_CLOSE:
		if ui.settings.CloseToTray {
			ui.hideInTray()
			return 0
		}
		ui.exit()
		return 0
	case win.WM_DESTROY:
		win.KillTimer(window, spinnerTimer)
		win.Shell_NotifyIcon(win.NIM_DELETE, &ui.tray)
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(window, message, wParam, lParam)
}
